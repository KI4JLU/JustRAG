package sandbox

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"strings"
	"testing"
)

func memFile(name, data string) File {
	return File{
		FileInfo: FileInfo{Name: name, Size: int64(len(data))},
		Open:     func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(data)), nil },
	}
}

func build(t *testing.T, head any, files []File) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := Write(w, "meta", head, files); err != nil {
		t.Fatal(err)
	}
	return &buf, w.Boundary()
}

func infosOf(files []File) []FileInfo {
	out := make([]FileInfo, len(files))
	for i, f := range files {
		out[i] = f.FileInfo
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	files := []File{memFile(`Übersicht "Q1".xlsx`, "alpha"), memFile("a b.csv", "x,y\n1,2\n")}
	buf, b := build(t, RunMeta{Code: "print(1)", TimeoutSeconds: 5, Files: infosOf(files)}, files)
	r := multipart.NewReader(buf, b)
	var meta RunMeta
	if err := ReadHead(r, "meta", &meta, 1<<20); err != nil {
		t.Fatal(err)
	}
	if meta.Code != "print(1)" || meta.TimeoutSeconds != 5 || len(meta.Files) != 2 {
		t.Fatalf("meta %+v", meta)
	}
	var names, datas []string
	err := ReadFiles(r, meta.Files, 1<<20, func(fi FileInfo, rd io.Reader) error {
		b, err := io.ReadAll(rd)
		names = append(names, fi.Name)
		datas = append(datas, string(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if names[0] != `Übersicht "Q1".xlsx` || names[1] != "a b.csv" || datas[0] != "alpha" || datas[1] != "x,y\n1,2\n" {
		t.Fatalf("got %q %q", names, datas)
	}
}

func readAll(t *testing.T, body []byte, boundary string, infos []FileInfo, max int64, each func(FileInfo, io.Reader) error) error {
	t.Helper()
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	var meta RunMeta
	if err := ReadHead(r, "meta", &meta, 1<<20); err != nil {
		t.Fatal(err)
	}
	if each == nil {
		each = func(_ FileInfo, rd io.Reader) error { _, err := io.Copy(io.Discard, rd); return err }
	}
	return ReadFiles(r, infos, max, each)
}

func TestReadFilesTooLarge(t *testing.T) {
	files := []File{memFile("a", "01234567890")}
	buf, b := build(t, RunMeta{}, files)
	for _, size := range []int64{11, 1} { // declared size must not matter
		err := readAll(t, buf.Bytes(), b, []FileInfo{{Name: "a", Size: size}}, 10, nil)
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("size %d: %v", size, err)
		}
	}
	// each ignoring the reader still counts the real bytes
	err := readAll(t, buf.Bytes(), b, []FileInfo{{Name: "a", Size: 1}}, 10, func(FileInfo, io.Reader) error { return nil })
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("unread: %v", err)
	}
}

func TestReadFilesTruncated(t *testing.T) {
	files := []File{memFile("a", strings.Repeat("z", 100)), memFile("b", "q")}
	buf, b := build(t, RunMeta{}, files)
	infos := infosOf(files)
	cut := bytes.Index(buf.Bytes(), []byte("zzzz")) + 50
	if err := readAll(t, buf.Bytes()[:cut], b, infos, 1<<20, nil); !errors.Is(err, ErrMalformed) {
		t.Fatalf("cut: %v", err)
	}
	// missing part
	buf2, b2 := build(t, RunMeta{}, files[:1])
	if err := readAll(t, buf2.Bytes(), b2, infos, 1<<20, nil); !errors.Is(err, ErrMalformed) {
		t.Fatalf("missing: %v", err)
	}
}

func TestReadFilesSurplusPart(t *testing.T) {
	files := []File{memFile("a", "1"), memFile("b", "2")}
	buf, b := build(t, RunMeta{}, files)
	if err := readAll(t, buf.Bytes(), b, infosOf(files)[:1], 1<<20, nil); !errors.Is(err, ErrMalformed) {
		t.Fatalf("surplus: %v", err)
	}
}

func TestReadHeadLimitAndName(t *testing.T) {
	buf, b := build(t, RunMeta{Code: strings.Repeat("x", 500)}, nil)
	var m RunMeta
	if err := ReadHead(multipart.NewReader(bytes.NewReader(buf.Bytes()), b), "meta", &m, 100); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("limit: %v", err)
	}
	if err := ReadHead(multipart.NewReader(bytes.NewReader(buf.Bytes()), b), "result", &m, 1<<20); !errors.Is(err, ErrMalformed) {
		t.Fatalf("name: %v", err)
	}
	if err := ReadHead(multipart.NewReader(strings.NewReader(""), "x"), "meta", &m, 10); !errors.Is(err, ErrMalformed) {
		t.Fatalf("empty: %v", err)
	}
}

func TestWriteSizeMismatch(t *testing.T) {
	f := memFile("a", "abc")
	f.Size = 2
	var buf bytes.Buffer
	if err := Write(multipart.NewWriter(&buf), "meta", RunMeta{}, []File{f}); err == nil {
		t.Fatal("want error")
	}
}

// endless yields prefix and then 'x' for ever; it fails the test once far more
// than any limit was read, so a missing bound cannot hang the suite.
type endless struct {
	t      *testing.T
	prefix io.Reader
	read   int
}

func (e *endless) Read(b []byte) (int, error) {
	if n, _ := e.prefix.Read(b); n > 0 {
		return n, nil
	}
	if e.read > 8<<20 {
		e.t.Error("kept reading an endless part")
		return 0, io.ErrUnexpectedEOF
	}
	for i := range b {
		b[i] = 'x'
	}
	e.read += len(b)
	return len(b), nil
}

func TestEndlessPart(t *testing.T) {
	const part = "--b\r\nContent-Disposition: form-data; name=\"meta\"\r\n\r\n"
	stream := func() *multipart.Reader {
		return multipart.NewReader(&endless{t: t, prefix: strings.NewReader(part)}, "b")
	}
	var m RunMeta
	if err := ReadHead(stream(), "meta", &m, 100); !errors.Is(err, ErrTooLarge) {
		t.Errorf("head: %v", err)
	}
	if err := ReadHead(stream(), "result", &m, 100); !errors.Is(err, ErrMalformed) {
		t.Errorf("wrong head: %v", err)
	}
	err := ReadFiles(stream(), []FileInfo{{Name: "a"}}, 100, func(_ FileInfo, r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	})
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("file: %v", err)
	}
}

func TestReadFilesCountsWireBytes(t *testing.T) {
	// Six wire bytes that a decoding reader would count as two.
	body := "--b\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n=41=42\r\n--b--\r\n"
	var got []byte
	err := ReadFiles(multipart.NewReader(strings.NewReader(body), "b"), []FileInfo{{Name: "a"}}, 6, func(_ FileInfo, r io.Reader) (err error) {
		got, err = io.ReadAll(r)
		return err
	})
	if err != nil || string(got) != "=41=42" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestReadFilesMissingTerminator(t *testing.T) {
	files := []File{memFile("a", "1")}
	buf, b := build(t, RunMeta{}, files)
	cut := bytes.TrimSuffix(buf.Bytes(), []byte("--\r\n"))
	if err := readAll(t, cut, b, infosOf(files), 10, nil); !errors.Is(err, ErrMalformed) {
		t.Fatalf("got %v", err)
	}
}
