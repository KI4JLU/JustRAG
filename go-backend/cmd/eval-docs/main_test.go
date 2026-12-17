package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadStream(t *testing.T) {
	ok := "data: {\"content\":\"Hallo \"}\n\n: ping\ndata: {\"content\":\"Welt\"}\n\ndata: [DONE]\n"
	got, err := readStream(strings.NewReader(ok))
	if err != nil || got != "Hallo Welt" {
		t.Fatalf("got %q, %v", got, err)
	}

	got, err = readStream(strings.NewReader("data: {\"content\":\"a\"}\ndata: {\"error\":\"boom\"}\ndata: [DONE]\n"))
	if err == nil || !strings.Contains(err.Error(), "boom") || got != "a" {
		t.Fatalf("error frame: got %q, %v", got, err)
	}

	got, err = readStream(strings.NewReader("data: {\"content\":\"a\"}\n"))
	if err == nil || !strings.Contains(err.Error(), "[DONE]") || got != "a" {
		t.Fatalf("missing DONE: got %q, %v", got, err)
	}
}

func TestLoadCases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cases.jsonl")
	body := "# comment\n\n" +
		`{"id":"a","file":"a.pdf","question":"q","layout":"L1","expected":[{"label":"x","amount_cents":100},{"label":"n","count":3}]}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cs, err := loadCases(path)
	if err != nil || len(cs) != 1 {
		t.Fatalf("got %+v, %v", cs, err)
	}
	if cs[0].ID != "a" || cs[0].Layout != "L1" || *cs[0].Expected[0].AmountCents != 100 || *cs[0].Expected[1].Count != 3 {
		t.Fatalf("decoded %+v", cs[0])
	}

	if err := os.WriteFile(path, []byte("{not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCases(path); err == nil {
		t.Fatal("malformed line must fail")
	}
}

func TestErrorsAreOwnBucket(t *testing.T) {
	var b bucket
	b.add(Result{Error: "HTTP 500", Total: 1})
	b.add(Result{Total: 1, Hits: 0})
	b.add(Result{Total: 1, Hits: 0, Flagged: true})
	b.add(Result{Total: 1, Hits: 1})
	if b.errors != 1 || b.unflaggedWrong != 1 || b.allHit != 1 || b.n != 4 {
		t.Fatalf("got %+v", b)
	}
}
