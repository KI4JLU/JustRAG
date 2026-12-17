package agentplugin

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type zipEntry struct {
	name string
	body string
	mode fs.FileMode
}

func buildZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		f, err := w.CreateHeader(h)
		require.NoError(t, err)
		_, err = f.Write([]byte(e.body))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

const skillMD = "---\nname: literature-review\ndescription: Research a topic across sources.\n---\n# Coordinate\nRead references/researcher.md.\n"

// Oracle: Parse on the hand-written file map of the same plugin.
func TestReadArchiveShapes(t *testing.T) {
	wantSkill := map[string]string{
		"skills/literature-review/SKILL.md":                 skillMD,
		"skills/literature-review/references/researcher.md": "researcher",
		"skills/literature-review/references/report.md":     "report",
	}
	cases := map[string]struct {
		zip  []byte
		want map[string]string
	}{
		"skill in one top folder, as Claude exports it": {buildZip(t,
			zipEntry{name: "literature-review/", mode: fs.ModeDir | 0o755},
			zipEntry{name: "literature-review/references/", mode: fs.ModeDir | 0o755},
			zipEntry{name: "literature-review/SKILL.md", body: skillMD},
			zipEntry{name: "literature-review/references/researcher.md", body: "researcher"},
			zipEntry{name: "literature-review/references/report.md", body: "report"},
			zipEntry{name: "__MACOSX/literature-review/._SKILL.md", body: "\x00\x05binary"},
			zipEntry{name: "literature-review/.DS_Store", body: "\x00binary"},
		), wantSkill},
		"skill at the root, folder named differently": {buildZip(t,
			zipEntry{name: "SKILL.md", body: skillMD},
			zipEntry{name: "references/researcher.md", body: "researcher"},
			zipEntry{name: "references/report.md", body: "report"},
		), wantSkill},
		"plugin tree at the root ignores unrelated files": {buildZip(t,
			zipEntry{name: "plugin.json", body: `{"name":"Studium","author":{"name":"x"}}`},
			zipEntry{name: "AGENTS.md", body: "Be brief."},
			zipEntry{name: "README.md", body: "\x00 not read"},
			zipEntry{name: "skills/werktage/SKILL.md", body: "---\nname: werktage\ndescription: Count workdays.\n---\nCount.\n"},
		), map[string]string{
			"plugin.json":              `{"name":"Studium","author":{"name":"x"}}`,
			"AGENTS.md":                "Be brief.",
			"skills/werktage/SKILL.md": "---\nname: werktage\ndescription: Count workdays.\n---\nCount.\n",
		}},
		"plugin tree in one top folder": {buildZip(t,
			zipEntry{name: "repo-main/.claude-plugin/plugin.json", body: `{"name":"Studium"}`},
			zipEntry{name: "repo-main/agents/fristen.md", body: "---\nname: fristen\ndescription: Deadlines.\n---\nCheck.\n"},
		), map[string]string{
			".claude-plugin/plugin.json": `{"name":"Studium"}`,
			"agents/fristen.md":          "---\nname: fristen\ndescription: Deadlines.\n---\nCheck.\n",
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			files, err := ReadArchive(tc.zip)
			require.NoError(t, err)
			require.Equal(t, tc.want, files)
			_, err = Parse(files)
			require.NoError(t, err)
		})
	}
}

func TestReadArchiveRefusesUnsafeZips(t *testing.T) {
	skill := zipEntry{name: "s/SKILL.md", body: skillMD}
	many := []zipEntry{skill}
	for i := range MaxFiles {
		many = append(many, zipEntry{name: fmt.Sprintf("s/r/%d.md", i), body: "x"})
	}
	big := []zipEntry{skill}
	for i := range 9 {
		big = append(big, zipEntry{name: fmt.Sprintf("s/r/%d.md", i), body: strings.Repeat("y", 60<<10)})
	}
	cases := map[string][]byte{
		"not a zip":             []byte("PK no zip"),
		"parent traversal":      buildZip(t, skill, zipEntry{name: "../evil.md", body: "x"}),
		"nested traversal":      buildZip(t, skill, zipEntry{name: "s/../../evil.md", body: "x"}),
		"absolute path":         buildZip(t, skill, zipEntry{name: "/etc/passwd", body: "x"}),
		"backslash path":        buildZip(t, skill, zipEntry{name: "s\\..\\evil.md", body: "x"}),
		"drive letter":          buildZip(t, skill, zipEntry{name: "C:/evil.md", body: "x"}),
		"symlink":               buildZip(t, skill, zipEntry{name: "s/link.md", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777}),
		"device":                buildZip(t, skill, zipEntry{name: "s/dev", mode: fs.ModeDevice | 0o644}),
		"duplicate entry":       buildZip(t, skill, zipEntry{name: "s/SKILL.md", body: skillMD}),
		"inflates past MaxFile": buildZip(t, skill, zipEntry{name: "s/r/bomb.md", body: strings.Repeat("0", 4<<20)}),
		"too many files":        buildZip(t, many...),
		"past MaxTotal":         buildZip(t, big...),
		"no plugin content":     buildZip(t, zipEntry{name: "README.md", body: "x"}),
		"two top folders":       buildZip(t, skill, zipEntry{name: "t/SKILL.md", body: skillMD}),
		"skill without a name":  buildZip(t, zipEntry{name: "SKILL.md", body: "no frontmatter"}),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ReadArchive(data)
			require.ErrorIs(t, err, ErrArchive)
		})
	}
	t.Run("larger than MaxArchive", func(t *testing.T) {
		_, err := ReadArchive(make([]byte, MaxArchive+1))
		require.ErrorIs(t, err, ErrArchive)
	})
}

// A header that understates the inflated size must still stop at the limit:
// the bound is the reader, not the declared size.
func TestReadArchiveBombWithLyingHeader(t *testing.T) {
	payload := bytes.Repeat([]byte{'a'}, 1<<20)
	var compressed bytes.Buffer
	fw, err := flate.NewWriter(&compressed, flate.BestCompression)
	require.NoError(t, err)
	_, err = fw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, fw.Close())
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create("s/SKILL.md")
	require.NoError(t, err)
	_, err = f.Write([]byte(skillMD))
	require.NoError(t, err)
	raw, err := w.CreateRaw(&zip.FileHeader{Name: "s/r/bomb.md", Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(payload),
		CompressedSize64: uint64(compressed.Len()), UncompressedSize64: 10})
	require.NoError(t, err)
	_, err = raw.Write(compressed.Bytes())
	require.NoError(t, err)
	require.NoError(t, w.Close())
	_, err = ReadArchive(buf.Bytes())
	require.ErrorIs(t, err, ErrArchive)
}

func TestContentHash(t *testing.T) {
	a := ContentHash(map[string]string{"a": "bc", "d": ""})
	require.Len(t, a, 64)
	require.Equal(t, a, ContentHash(map[string]string{"d": "", "a": "bc"}))
	require.NotEqual(t, a, ContentHash(map[string]string{"a": "b", "cd": ""}), "length prefixes keep path and body apart")
}

// Oracle: the end record must agree with the records archive/zip would read,
// and an oversized directory is refused before archive/zip allocates it.
func TestReadArchiveDirectoryBounds(t *testing.T) {
	ten := []zipEntry{{name: "s/SKILL.md", body: skillMD}}
	for i := range 9 {
		ten = append(ten, zipEntry{name: fmt.Sprintf("s/r/%d.md", i), body: "x"})
	}
	data := buildZip(t, ten...)
	_, err := ReadArchive(data)
	require.NoError(t, err)
	lying := bytes.Clone(data)
	end := bytes.LastIndex(lying, []byte{0x50, 0x4b, 0x05, 0x06})
	binary.LittleEndian.PutUint16(lying[end+8:], 5)
	binary.LittleEndian.PutUint16(lying[end+10:], 5)
	_, err = ReadArchive(lying)
	require.ErrorIs(t, err, ErrArchive, "a count that understates the records")
	prefixed := append([]byte("#!/bin/sh\nexit 0\n"), data...)
	_, err = ReadArchive(prefixed)
	require.ErrorIs(t, err, ErrArchive, "data before the archive")
	var many []zipEntry
	for i := range maxArchiveEntries + 1 {
		many = append(many, zipEntry{name: fmt.Sprintf("d%d/", i), mode: fs.ModeDir | 0o755})
	}
	_, err = ReadArchive(buildZip(t, append(many, zipEntry{name: "SKILL.md", body: skillMD})...))
	require.ErrorIs(t, err, ErrArchive, "more entries than a sync's tree")
}

func TestReadArchiveEdgeShapes(t *testing.T) {
	_, err := ReadArchive(buildZip(t, zipEntry{name: "s/SKILL.md", body: skillMD},
		zipEntry{name: "s/link/", mode: fs.ModeSymlink | 0o777}))
	require.ErrorIs(t, err, ErrArchive, "a symlink spelled as a directory")
	_, err = ReadArchive(buildZip(t, zipEntry{name: "s/SKILL.md", body: skillMD},
		zipEntry{name: "s/r/", mode: fs.ModeDir | 0o755}, zipEntry{name: "s/r/", mode: fs.ModeDir | 0o755}))
	require.ErrorIs(t, err, ErrArchive, "a repeated directory")
	// A skill exported in a folder that happens to be named like a plugin folder.
	files, err := ReadArchive(buildZip(t, zipEntry{name: "skills/SKILL.md", body: skillMD}, zipEntry{name: "skills/notes.md", body: "n"}))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"skills/literature-review/SKILL.md": skillMD, "skills/literature-review/notes.md": "n"}, files)
}

// The zip of the issue, as Claude exports a skill, when it is on this machine.
func TestReadArchiveClaudeExport(t *testing.T) {
	data, err := os.ReadFile(os.Getenv("AGENT_PLUGIN_TEST_ZIP"))
	if err != nil {
		t.Skip("set AGENT_PLUGIN_TEST_ZIP to a Claude skill export")
	}
	files, err := ReadArchive(data)
	require.NoError(t, err)
	snap, err := Parse(files)
	require.NoError(t, err)
	require.Len(t, snap.Skills, 1)
	t.Log(snap.Skills[0].Name, len(snap.Skills[0].Files))
}

func TestReadArchiveRound2Shapes(t *testing.T) {
	data := buildZip(t, zipEntry{name: "s/SKILL.md", body: skillMD})
	end := bytes.LastIndex(data, []byte{0x50, 0x4b, 0x05, 0x06})
	sentinel := bytes.Clone(data)
	binary.LittleEndian.PutUint32(sentinel[end+12:], 0xffff)
	_, err := ReadArchive(sentinel)
	require.ErrorIs(t, err, ErrArchive, "a directory size archive/zip reads as a ZIP64 sentinel")
	// A self-extracting zip whose offsets account for its prefix.
	prefix := []byte("#!/bin/sh\nexit 0\n")
	var buf bytes.Buffer
	buf.Write(prefix)
	w := zip.NewWriter(&buf)
	w.SetOffset(int64(len(prefix)))
	f, err := w.Create("s/SKILL.md")
	require.NoError(t, err)
	_, err = f.Write([]byte(skillMD))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	_, err = ReadArchive(buf.Bytes())
	require.ErrorIs(t, err, ErrArchive, "data before the first entry")
	// A plugin tree wrapped in a folder that is named like a plugin folder.
	files, err := ReadArchive(buildZip(t,
		zipEntry{name: "skills/plugin.json", body: `{"name":"Wrapped"}`},
		zipEntry{name: "skills/AGENTS.md", body: "Be brief."},
		zipEntry{name: "skills/skills/werktage/SKILL.md", body: "---\nname: werktage\ndescription: Count.\n---\nCount.\n"}))
	require.NoError(t, err)
	_, err = Parse(files)
	require.NoError(t, err)
	require.Contains(t, files, "skills/werktage/SKILL.md")
	// An ordinary root plugin with only skills/ stays at the root.
	files, err = ReadArchive(buildZip(t, zipEntry{name: "skills/werktage/SKILL.md", body: "---\nname: werktage\ndescription: Count.\n---\nCount.\n"}))
	require.NoError(t, err)
	require.Contains(t, files, "skills/werktage/SKILL.md")
}

func TestReadArchiveWrappedWithoutManifest(t *testing.T) {
	agent := "---\nname: research\ndescription: Research.\n---\nResearch.\n"
	files, err := ReadArchive(buildZip(t, zipEntry{name: "agents/agents/research.md", body: agent}))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"agents/research.md": agent}, files)
	skill := "---\nname: research\ndescription: Research.\n---\nResearch.\n"
	files, err = ReadArchive(buildZip(t, zipEntry{name: "skills/skills/research/SKILL.md", body: skill}))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"skills/research/SKILL.md": skill}, files)
	// The ordinary root tree keeps its root.
	files, err = ReadArchive(buildZip(t, zipEntry{name: "agents/research.md", body: agent}))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"agents/research.md": agent}, files)
}
