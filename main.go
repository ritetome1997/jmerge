package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxLineBytes = 4 << 20

const usage = `usage: jmerge [flags] file.jsonl [file.jsonl ...]

Merge JSONL shards by key, keeping the record with the newest timestamp.

flags:
  --key NAME      key field (default "id")
  --time NAME     timestamp field (default "updated_at")
  --out PATH      output file (default stdout)
  --stats         print merge counters to stderr
  -h, --help      show this help
`

type options struct {
	keyField  string
	timeField string
	outPath   string
	stats     bool
	files     []string
}

type record struct {
	key   string
	raw   []byte
	ts    time.Time
	hasTS bool
	order int
}

type mergeStats struct {
	shards     int
	lines      int
	keys       int
	duplicates int
	blanks     int
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "jmerge:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer, stderr io.Writer) error {
	opts, help, err := parseArgs(args)
	if err != nil {
		return err
	}
	if help {
		fmt.Fprint(stdout, usage)
		return nil
	}
	if len(opts.files) == 0 {
		return fmt.Errorf("no input files (use - for stdin)")
	}
	records, stats, err := mergeFiles(opts.files, opts.keyField, opts.timeField)
	if err != nil {
		return err
	}
	if err := writeRecords(opts.outPath, records, stdout); err != nil {
		return err
	}
	if opts.stats {
		fmt.Fprintf(stderr, "shards=%d lines=%d keys=%d duplicates=%d blanks=%d",
			stats.shards, stats.lines, stats.keys, stats.duplicates, stats.blanks)
		fmt.Fprintln(stderr)
	}
	return nil
}

func parseArgs(args []string) (options, bool, error) {
	opts := options{keyField: "id", timeField: "updated_at"}
	var files []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			return opts, true, nil
		case arg == "--stats":
			opts.stats = true
		case arg == "--":
			files = append(files, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(arg, "--key="):
			opts.keyField = strings.TrimPrefix(arg, "--key=")
		case arg == "--key":
			i++
			if i >= len(args) {
				return opts, false, fmt.Errorf("--key needs a value")
			}
			opts.keyField = args[i]
		case strings.HasPrefix(arg, "--time="):
			opts.timeField = strings.TrimPrefix(arg, "--time=")
		case arg == "--time":
			i++
			if i >= len(args) {
				return opts, false, fmt.Errorf("--time needs a value")
			}
			opts.timeField = args[i]
		case strings.HasPrefix(arg, "--out="):
			opts.outPath = strings.TrimPrefix(arg, "--out=")
		case arg == "--out":
			i++
			if i >= len(args) {
				return opts, false, fmt.Errorf("--out needs a value")
			}
			opts.outPath = args[i]
		case strings.HasPrefix(arg, "-") && arg != "-":
			return opts, false, fmt.Errorf("unknown flag %q", arg)
		default:
			files = append(files, arg)
		}
	}
	if opts.keyField == "" {
		return opts, false, fmt.Errorf("key field must not be empty")
	}
	if opts.timeField == "" {
		return opts, false, fmt.Errorf("time field must not be empty")
	}
	opts.files = files
	return opts, false, nil
}

func mergeFiles(paths []string, keyField, timeField string) (map[string]record, mergeStats, error) {
	out := make(map[string]record)
	stats := mergeStats{shards: len(paths)}
	order := 0
	for _, path := range paths {
		f, err := openInput(path)
		if err != nil {
			return nil, stats, err
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
		lineNo := 0
		for scanner.Scan() {
			lineNo++
			raw := bytes.TrimSpace(scanner.Bytes())
			if len(raw) == 0 {
				stats.blanks++
				continue
			}
			stats.lines++
			key, ts, hasTS, err := parseRecord(raw, keyField, timeField)
			if err != nil {
				f.Close()
				return nil, stats, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			order++
			cand := record{key: key, raw: append([]byte(nil), raw...), ts: ts, hasTS: hasTS, order: order}
			prev, exists := out[key]
			if exists {
				stats.duplicates++
				if newerRecord(cand, prev) {
					out[key] = cand
				}
				continue
			}
			out[key] = cand
		}
		if err := scanner.Err(); err != nil {
			f.Close()
			return nil, stats, fmt.Errorf("%s: %w", path, err)
		}
		if err := f.Close(); err != nil {
			return nil, stats, fmt.Errorf("%s: %w", path, err)
		}
	}
	stats.keys = len(out)
	return out, stats, nil
}

func openInput(path string) (io.ReadCloser, error) {
	if path == "-" {
		return io.NopCloser(os.Stdin), nil
	}
	return os.Open(path)
}

func parseRecord(raw []byte, keyField, timeField string) (string, time.Time, bool, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", time.Time{}, false, fmt.Errorf("invalid json: %w", err)
	}
	if obj == nil {
		return "", time.Time{}, false, fmt.Errorf("record is not an object")
	}
	keyRaw, ok := obj[keyField]
	if !ok {
		return "", time.Time{}, false, fmt.Errorf("missing key field %q", keyField)
	}
	var key string
	if err := json.Unmarshal(keyRaw, &key); err != nil {
		return "", time.Time{}, false, fmt.Errorf("key field %q is not a string", keyField)
	}
	if key == "" {
		return "", time.Time{}, false, fmt.Errorf("key field %q is empty", keyField)
	}
	timeRaw, ok := obj[timeField]
	if !ok {
		return key, time.Time{}, false, nil
	}
	ts, err := parseTimestamp(timeRaw)
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("time field %q: %w", timeField, err)
	}
	return key, ts, true, nil
}

func parseTimestamp(raw json.RawMessage) (time.Time, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return time.Time{}, err
		}
		ts, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse %q: %w", s, err)
		}
		return ts, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return time.Time{}, err
	}
	num, ok := value.(json.Number)
	if !ok {
		return time.Time{}, fmt.Errorf("timestamp must be RFC3339 string or epoch number")
	}
	f, err := strconv.ParseFloat(num.String(), 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse epoch %q: %w", num, err)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return time.Time{}, fmt.Errorf("invalid epoch %q", num)
	}
	sec := int64(f)
	nsec := int64((f - float64(sec)) * 1e9)
	return time.Unix(sec, nsec).UTC(), nil
}

func newerRecord(cand, prev record) bool {
	if cand.hasTS != prev.hasTS {
		return cand.hasTS
	}
	if cand.hasTS && !cand.ts.Equal(prev.ts) {
		return cand.ts.After(prev.ts)
	}
	return cand.order > prev.order
}

func writeRecords(outPath string, records map[string]record, stdout io.Writer) error {
	keys := make([]string, 0, len(records))
	for key := range records {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var writer io.Writer = stdout
	var file *os.File
	if outPath != "" && outPath != "-" {
		var err error
		file, err = os.Create(outPath)
		if err != nil {
			return err
		}
		writer = file
	}
	bw := bufio.NewWriter(writer)
	for _, key := range keys {
		if _, err := bw.Write(records[key].raw); err != nil {
			if file != nil {
				file.Close()
			}
			return err
		}
		if err := bw.WriteByte(10); err != nil {
			if file != nil {
				file.Close()
			}
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		if file != nil {
			file.Close()
		}
		return err
	}
	if file != nil {
		return file.Close()
	}
	return nil
}
