package agentplugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxArchive is the largest zip an admin may upload, the packed limit of a Git sync.
const MaxArchive = 8 << 20

// maxArchiveEntries bounds the zip's central directory like the 2,048 tree
// entries of a sync, before any entry is read.
const maxArchiveEntries = 2048

// ErrArchive marks an upload that is not a readable, safe plugin zip.
var ErrArchive = errors.New("invalid plugin archive")

func archiveError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrArchive}, args...)...)
}

// ReadArchive turns an uploaded zip into the file map Parse takes. The zip holds
// one skill (SKILL.md at its root) or a plugin tree (plugin.json, AGENTS.md,
// agents/, skills/, .mcp.json), either at the root or inside one top folder as
// Claude exports a skill. A single skill becomes skills/<name>/… with the name
// from its frontmatter.
//
// Only names are trusted until the layout is known: every entry must be a
// regular file or a directory under a clean relative path, and only the files
// Parse reads are inflated, each bounded by MaxFile and together by MaxTotal.
func ReadArchive(data []byte) (map[string]string, error) {
	if len(data) > MaxArchive {
		return nil, archiveError("larger than %d bytes", MaxArchive)
	}
	if err := checkDirectory(data); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, archiveError("not a zip: %v", err)
	}
	if len(zr.File) > maxArchiveEntries {
		return nil, archiveError("more than %d entries", maxArchiveEntries)
	}
	entries := map[string]*zip.File{}
	seen := map[string]bool{}
	for _, f := range zr.File {
		name, keep, err := archiveEntry(f)
		if err != nil {
			return nil, err
		}
		if seen[f.Name] {
			return nil, archiveError("duplicate entry %q", f.Name)
		}
		seen[f.Name] = true
		if keep {
			if entries[name] != nil {
				return nil, archiveError("duplicate entry %q", name)
			}
			entries[name] = f
		}
	}
	root, skill, err := archiveLayout(slices.Sorted(maps.Keys(entries)))
	if err != nil {
		return nil, err
	}
	var picked []string
	for name := range entries {
		rel, ok := strings.CutPrefix(name, root)
		if ok && (skill || Relevant(rel)) {
			picked = append(picked, name)
		}
	}
	slices.Sort(picked)
	if len(picked) > MaxFiles {
		return nil, archiveError("more than %d plugin files", MaxFiles)
	}
	read := map[string]string{}
	total := 0
	for _, name := range picked {
		body, err := readEntry(entries[name], MaxTotal-total)
		if err != nil {
			return nil, archiveError("%s: %v", name, err)
		}
		total += len(body)
		read[strings.TrimPrefix(name, root)] = body
	}
	if !skill {
		return read, nil
	}
	var def Skill
	if _, err := markdown(read["SKILL.md"], &def); err != nil || !slug.MatchString(def.Name) {
		return nil, archiveError("SKILL.md needs frontmatter with a valid name")
	}
	files := make(map[string]string, len(read))
	for rel, body := range read {
		files["skills/"+def.Name+"/"+rel] = body
	}
	return files, nil
}

// archiveEntry validates one central-directory entry by its header alone. keep
// is false for directories and for the metadata macOS adds to a zip.
func archiveEntry(f *zip.File) (name string, keep bool, err error) {
	name = f.Name
	dir := strings.HasSuffix(name, "/")
	clean := strings.TrimSuffix(name, "/")
	if !utf8.ValidString(name) || len(name) > 240 || strings.ContainsAny(name, "\\:\x00") || !fs.ValidPath(clean) || clean == "." {
		return "", false, archiveError("unsafe entry name %q", name)
	}
	if f.Flags&0x1 != 0 {
		return "", false, archiveError("encrypted entry %q", name)
	}
	mode := f.Mode()
	if dir || mode.IsDir() {
		// archive/zip adds ModeDir to any name ending in "/", so a symlink or
		// device spelled as a directory keeps its other type bits: refuse it.
		if !dir || mode.Type() != fs.ModeDir {
			return "", false, archiveError("entry %q is not a plain directory", name)
		}
		return "", false, nil
	}
	if !mode.IsRegular() {
		// Symlinks, devices and other special files never reach the plugin.
		return "", false, archiveError("entry %q is not a regular file", name)
	}
	base := clean[strings.LastIndex(clean, "/")+1:]
	if clean == "__MACOSX" || strings.HasPrefix(clean, "__MACOSX/") || base == ".DS_Store" {
		return "", false, nil
	}
	return clean, true, nil
}

// archiveLayout finds where the content starts: at the root or inside a single
// top folder, and whether it is one skill or a plugin tree. A SKILL.md wins, so
// a skill may keep its own agents/ or skills/ resource folders.
func archiveLayout(names []string) (root string, skill bool, err error) {
	detect := func(prefix string) (found, skill bool) {
		plugin := false
		for _, name := range names {
			rel, ok := strings.CutPrefix(name, prefix)
			if !ok {
				continue
			}
			if rel == "SKILL.md" {
				return true, true
			}
			plugin = plugin || Relevant(rel)
		}
		return plugin, false
	}
	wrapper := ""
	if len(names) > 0 {
		top, _, nested := strings.Cut(names[0], "/")
		single := nested
		for _, name := range names {
			single = single && strings.HasPrefix(name, top+"/")
		}
		if single {
			wrapper = top + "/"
		}
	}
	// A skill first, at the root or in the one top folder (even one named
	// skills/ or agents/), then a plugin tree in the same two places.
	rootFound, rootSkill := detect("")
	if rootSkill {
		return "", true, nil
	}
	if wrapper != "" && slices.Contains(names, wrapper+"SKILL.md") {
		return wrapper, true, nil
	}
	// A top folder named skills/ or agents/ can wrap a whole plugin tree: take
	// the wrapper when only it holds definitions where Parse expects them.
	if wrapper != "" && hasDefinitions(names, wrapper) && !hasDefinitions(names, "") {
		return wrapper, false, nil
	}
	if rootFound {
		return "", false, nil
	}
	if wrapper != "" {
		if found, _ := detect(wrapper); found {
			return wrapper, false, nil
		}
	}
	return "", false, archiveError("no SKILL.md or plugin files at the top level")
}

// checkDirectory walks the central directory before archive/zip reads it, so
// an 8 MiB zip of tiny entries cannot make the reader allocate a record for
// each of them. archive/zip reads records until the signature stops; this
// counts them the same way and demands the plain layout every zip tool
// writes: one directory right before the end record, no ZIP64, no prefix.
func checkDirectory(data []byte) error {
	const endLen, recordLen = 22, 46
	if len(data) < 4 || binary.LittleEndian.Uint32(data) != 0x04034b50 {
		return archiveError("not a zip starting with a file entry")
	}
	end := -1
	for i := len(data) - endLen; i >= 0 && i >= len(data)-endLen-0xffff; i-- {
		if binary.LittleEndian.Uint32(data[i:]) == 0x06054b50 && i+endLen+int(binary.LittleEndian.Uint16(data[i+20:])) <= len(data) {
			end = i
			break
		}
	}
	if end < 0 {
		return archiveError("not a zip: no end of central directory")
	}
	count := int(binary.LittleEndian.Uint16(data[end+10:]))
	size := int64(binary.LittleEndian.Uint32(data[end+12:]))
	offset := int64(binary.LittleEndian.Uint32(data[end+16:]))
	// archive/zip looks for ZIP64 records when any field holds its sentinel
	// (it checks the size against 0xffff), or a ZIP64 locator precedes the end.
	zip64 := count == 0xffff || size == 0xffff || size == 0xffffffff || offset == 0xffffffff ||
		end >= 20 && binary.LittleEndian.Uint32(data[end-20:]) == 0x07064b50
	if zip64 || count > maxArchiveEntries || offset+size != int64(end) {
		return archiveError("unsupported or oversized zip directory")
	}
	pos, records := int(offset), 0
	for pos+recordLen <= end && binary.LittleEndian.Uint32(data[pos:]) == 0x02014b50 {
		records++
		if records > maxArchiveEntries {
			return archiveError("more than %d entries", maxArchiveEntries)
		}
		pos += recordLen + int(binary.LittleEndian.Uint16(data[pos+28:])) + int(binary.LittleEndian.Uint16(data[pos+30:])) + int(binary.LittleEndian.Uint16(data[pos+32:]))
	}
	if records != count || pos != end {
		return archiveError("inconsistent zip directory")
	}
	return nil
}

// hasDefinitions reports whether any name under prefix sits where Parse reads
// a definition: a manifest, AGENTS.md, .mcp.json, agents/<name>.md or
// skills/<name>/SKILL.md.
func hasDefinitions(names []string, prefix string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		rel, ok := strings.CutPrefix(name, prefix)
		parts := strings.Split(rel, "/")
		return ok && (rel == "plugin.json" || rel == ".claude-plugin/plugin.json" || rel == "AGENTS.md" || rel == ".mcp.json" ||
			len(parts) == 2 && parts[0] == "agents" && strings.HasSuffix(rel, ".md") ||
			len(parts) == 3 && parts[0] == "skills" && parts[2] == "SKILL.md")
	})
}

// readEntry inflates at most MaxFile bytes and no more than budget, so a
// compression bomb stops at the limit. Reading to EOF checks the CRC.
func readEntry(f *zip.File, budget int) (string, error) {
	limit := min(MaxFile, budget)
	if f.UncompressedSize64 > uint64(limit) {
		return "", errors.New("file size limit exceeded")
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	body, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return "", err
	}
	if len(body) > limit {
		return "", errors.New("file size limit exceeded")
	}
	return string(body), nil
}

// ContentHash identifies an uploaded revision: the lowercase hex SHA-256 of
// its sorted, length-prefixed paths and contents. A Git commit has 40 hex
// characters, an upload 64, so the two never collide. The same files give the
// same revision, whatever the zip's timestamps or order.
func ContentHash(files map[string]string) string {
	h := sha256.New()
	for _, path := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%d:%s%d:%s", len(path), path, len(files[path]), files[path])
	}
	return hex.EncodeToString(h.Sum(nil))
}
