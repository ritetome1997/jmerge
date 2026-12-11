# jmerge

Merge JSONL shards by key without loading the whole set into memory. The
common case is a pile of `parts/*.jsonl` from parallel workers where later
shards may carry fresher versions of the same record.

## Behavior

- Reads each shard with `bufio.Scanner`; line size capped at 4 MiB.
- Key defaults to `id`; timestamp defaults to `updated_at`.
- Timestamps can be RFC3339 strings or Unix epoch seconds.
- Keeps the record with the greatest timestamp.
- Equal timestamps: later input order wins.
- Missing timestamp: treated as older than any timestamped record.
- Output is sorted by key, one original JSON line per record.
- Blank lines are skipped; malformed JSON fails with file and line.

## Usage

```sh
jmerge parts/*.jsonl --key id --time updated_at --out merged.jsonl
```

Flags can appear before or after file arguments.

```text
--key NAME      key field (default "id")
--time NAME     timestamp field (default "updated_at")
--out PATH      output file (default stdout)
--stats         counters to stderr
```

Check the merge without writing a file:

```sh
jmerge parts/*.jsonl --stats > merged.jsonl
```

## Caveats

- Key values must be non-empty JSON strings.
- Unknown fields are preserved because the original line is emitted.
- A record with no timestamp only wins against another record with no timestamp.
- Duplicate keys count toward `--stats`, not a separate report file.

## Tests

```sh
go test ./...
```
