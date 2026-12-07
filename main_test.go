package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseArgsInterspersed(t *testing.T) {
	opts, help, err := parseArgs([]string{"parts/a.jsonl", "--key", "id", "--time", "ts", "--stats", "parts/b.jsonl"})
	if err != nil {
		t.Fatal(err)
	}
	if help {
		t.Fatal("unexpected help")
	}
	if opts.keyField != "id" || opts.timeField != "ts" || !opts.stats {
		t.Fatalf("unexpected options: %+v", opts)
	}
	if len(opts.files) != 2 || opts.files[0] != "parts/a.jsonl" || opts.files[1] != "parts/b.jsonl" {
		t.Fatalf("unexpected files: %v", opts.files)
	}
}

func TestParseArgsUnknownFlag(t *testing.T) {
	if _, _, err := parseArgs([]string{"--bogus"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseTimestamp(t *testing.T) {
	rfc, err := parseTimestamp([]byte(`"2024-01-02T03:04:05Z"`))
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := parseTimestamp([]byte(`1704164645`))
	if err != nil {
		t.Fatal(err)
	}
	if !rfc.Equal(epoch) {
		t.Fatalf("timestamps differ: %s vs %s", rfc, epoch)
	}
}

func TestMergeNewestWins(t *testing.T) {
	dir := t.TempDir()
	a := writeFile(t, dir, "a.jsonl", `{"id":"a","updated_at":"2024-01-01T00:00:00Z","v":1}
{"id":"b","updated_at":"2024-01-03T00:00:00Z","v":2}
`)
	b := writeFile(t, dir, "b.jsonl", `{"id":"a","updated_at":"2024-01-02T00:00:00Z","v":3}
{"id":"c","updated_at":"2024-01-01T00:00:00Z","v":4}
`)
	records, stats, err := mergeFiles([]string{a, b}, "id", "updated_at")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 {
		t.Fatalf("got %d keys", len(records))
	}
	if !strings.Contains(string(records["a"].raw), `"v":3`) {
		t.Fatalf("newest record not kept: %s", records["a"].raw)
	}
	if stats.duplicates != 1 {
		t.Fatalf("duplicates = %d", stats.duplicates)
	}
}

func TestMergeTieLastWins(t *testing.T) {
	dir := t.TempDir()
	a := writeFile(t, dir, "a.jsonl", `{"id":"x","updated_at":"2024-01-01T00:00:00Z","v":1}
`)
	b := writeFile(t, dir, "b.jsonl", `{"id":"x","updated_at":"2024-01-01T00:00:00Z","v":2}
`)
	records, _, err := mergeFiles([]string{a, b}, "id", "updated_at")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(records["x"].raw), `"v":2`) {
		t.Fatalf("tie should keep later record: %s", records["x"].raw)
	}
}

func TestRunWritesSortedOutput(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, dir, "in.jsonl", `{"id":"z","updated_at":1,"v":"z"}
{"id":"a","updated_at":2,"v":"a"}
`)
	out := filepath.Join(dir, "out.jsonl")
	var stdout, stderr bytes.Buffer
	if err := run([]string{in, "--out", out, "--stats"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d", len(lines))
	}
	if !strings.Contains(lines[0], `"id":"a"`) || !strings.Contains(lines[1], `"id":"z"`) {
		t.Fatalf("not sorted: %v", lines)
	}
	if !strings.Contains(stderr.String(), "keys=2") {
		t.Fatalf("stats = %q", stderr.String())
	}
}

func TestMissingTimestampLoses(t *testing.T) {
	dir := t.TempDir()
	a := writeFile(t, dir, "a.jsonl", `{"id":"k","v":1}
`)
	b := writeFile(t, dir, "b.jsonl", `{"id":"k","updated_at":"2024-01-01T00:00:00Z","v":2}
`)
	records, _, err := mergeFiles([]string{a, b}, "id", "updated_at")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(records["k"].raw), `"v":2`) {
		t.Fatalf("timestamped record should win: %s", records["k"].raw)
	}
}

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
