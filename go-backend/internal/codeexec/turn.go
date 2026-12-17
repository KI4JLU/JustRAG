// Package codeexec runs Python code in the sandbox service with the files of
// a chat turn. The chat attaches a Turn to the context; the code_exec tool
// calls Executor.Run. Without a Turn nothing runs, which keeps the tool out of
// every path that does not know about it.
package codeexec

import (
	"context"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// OutputFile is a file the code wrote, stored as a user file. Content the user
// already had keeps its existing id, so one id can appear under two names.
type OutputFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mime string `json:"mime"`
	Size int64  `json:"size"`
}

// Turn holds the files of one chat turn: what the user attached and what the
// code wrote. Its runs take place one after another.
type Turn struct {
	userID string
	files  []userfiles.UserFile // newest first
	slot   chan struct{}        // taken while a run is in progress
	// textLimit caps the report of a run, see LimitText.
	textLimit int

	mu      sync.Mutex
	outputs []OutputFile // oldest first
	derived []DerivedFile
}

// NewTurn starts a turn of the user with the conversation's files, newest
// first.
func NewTurn(userID string, files []userfiles.UserFile) *Turn {
	return &Turn{userID: userID, files: slices.Clone(files), slot: make(chan struct{}, 1)}
}

// LimitText caps the text a run hands the model at max bytes, counted as
// JSON; 0, the default, leaves the program's whole output in it. Call it
// before the first run.
func (t *Turn) LimitText(max int) { t.textLimit = max }

// DerivedFile is a file made from the turn's files, such as the text or the
// tables of an attachment. It lives in memory only.
type DerivedFile struct {
	Name string
	Data []byte
}

// AddDerived offers files to every run of the turn. They are never stored: no
// user file row and no blob is made for them.
func (t *Turn) AddDerived(files ...DerivedFile) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, f := range files {
		if f.Data == nil {
			f.Data = []byte{} // non-nil marks a derived input
		}
		t.derived = append(t.derived, f)
	}
}

// Restore adds the outputs of the same turn from an earlier request, in the
// order Outputs returned them.
func (t *Turn) Restore(files []userfiles.UserFile) {
	for _, f := range files {
		t.addOutput(OutputFile{ID: f.ID, Name: f.Name, Mime: f.Mime, Size: f.Size})
	}
}

// Outputs returns the stored files, oldest first; never nil.
func (t *Turn) Outputs() []OutputFile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]OutputFile{}, t.outputs...)
}

// addOutput makes o the newest output. The same file written again moves up
// instead of appearing twice.
func (t *Turn) addOutput(o OutputFile) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.outputs = slices.DeleteFunc(t.outputs, func(p OutputFile) bool { return p.ID == o.ID && p.Name == o.Name })
	t.outputs = append(t.outputs, o)
}

// lock waits for the turn's earlier runs.
func (t *Turn) lock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case t.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *Turn) unlock() { <-t.slot }

// input is a file offered to a run under a name that is unique in the turn.
// A derived input has data (non-nil) and no id.
type input struct {
	id, name string
	data     []byte
	size     int64 // as stored with the row; the real one counts in a run
	derived  int   // position in AddDerived order; -1 for a stored file
}

// Mount is the name a file of the turn has in the sandbox's input directory.
type Mount struct {
	UserFileID   string // "" for a derived file
	DerivedIndex int    // position in AddDerived call order; -1 for a stored file
	Name         string
	// Fits reports whether a run gets the file within its limits (100 files,
	// 50 MiB), by the sizes known now. Files the code writes come first in the
	// next run and can push out the last ones.
	Fits bool
}

// Mounts returns the names the turn's files are mounted under, in the order
// of inputs; it shares inputs' code, so the names agree with every run but a
// skill script's, which keeps "skills" for itself.
func (t *Turn) Mounts() []Mount {
	ins := t.inputs("")
	out := make([]Mount, len(ins))
	files, budget := 0, int64(maxInputBytes)
	for i, in := range ins {
		out[i] = Mount{UserFileID: in.id, DerivedIndex: in.derived, Name: in.name}
		// As fetchInputs: a file over the budget is left out, later ones may fit.
		if files < maxInputFiles && in.size <= budget {
			files++
			budget -= in.size
			out[i].Fits = true
		}
	}
	return out
}

// inputs returns the turn's files, newest first: outputs, then attachments,
// then derived files.
// The newest file of a name keeps it, older ones get a number.
func (t *Turn) inputs(reserved string) []input {
	var ins []input
	type key struct{ id, name string }
	seen := map[key]bool{}
	add := func(id, name string, size int64) {
		in := input{id: id, name: SafeName(name), size: size, derived: -1}
		if k := (key{in.id, in.name}); !seen[k] {
			seen[k] = true
			ins = append(ins, in)
		}
	}
	for _, o := range slices.Backward(t.Outputs()) {
		add(o.ID, o.Name, o.Size)
	}
	for _, f := range t.files {
		add(f.ID, f.Name, f.Size)
	}
	t.mu.Lock()
	for i, d := range t.derived {
		ins = append(ins, input{name: SafeName(d.Name), data: d.Data, size: int64(len(d.Data)), derived: i})
	}
	t.mu.Unlock()

	// Plain names first, so a numbered name never takes a real one.
	taken := map[string]bool{reserved: true}
	var again []int
	for i, in := range ins {
		if taken[in.name] {
			again = append(again, i)
		}
		taken[in.name] = true
	}
	for _, i := range again {
		plain := ins[i].name
		for n := 2; taken[ins[i].name]; n++ {
			ins[i].name = numbered(plain, n)
		}
		taken[ins[i].name] = true
	}
	return ins
}

type turnKey struct{}

// WithTurn attaches the turn whose files code_exec may use.
func WithTurn(ctx context.Context, t *Turn) context.Context {
	return context.WithValue(ctx, turnKey{}, t)
}

func turnFrom(ctx context.Context) *Turn {
	t, _ := ctx.Value(turnKey{}).(*Turn)
	return t
}

// maxNameBytes is also the limit of the runner's file system.
const maxNameBytes = uploadcheck.MaxFileNameBytes

// unsafeRune matches control characters and those that reverse the direction
// of text, which can disguise a file's extension.
func unsafeRune(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }

// baseName cuts everything up to the last separator of any system. It returns
// "" if no usable name is left.
func baseName(name string) string {
	name = strings.ToValidUTF8(name, "_")
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	if strings.TrimSpace(name) == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

// outputName returns the safe name of a file from the sandbox, or false.
func outputName(name string) (string, bool) {
	name = baseName(name)
	return name, name != "" && len(name) <= maxNameBytes && !strings.ContainsFunc(name, unsafeRune)
}

// SafeName makes the name of a user's file safe; every file gets one. It is
// the name a file has in the sandbox before collisions are numbered.
func SafeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unsafeRune(r) {
			return '_'
		}
		return r
	}, baseName(name))
	if name == "" {
		name = "file"
	}
	return withSuffix(name, "")
}

func numbered(name string, n int) string {
	return withSuffix(name, " ("+strconv.Itoa(n)+")")
}

// withSuffix puts suffix before the extension and shortens the stem to fit.
func withSuffix(name, suffix string) string {
	ext := path.Ext(name)
	if len(ext) > 20 || ext == name { // a sentence with a dot, or a dotfile
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	return cut(stem, maxNameBytes-len(suffix)-len(ext)) + suffix + ext
}

// cut returns at most max bytes of s without splitting a character.
func cut(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
