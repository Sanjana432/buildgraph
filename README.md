# BuildGraph

BuildGraph lets a developer trace why a local build reruns some tasks and reuses others. It saves task results alongside their input fingerprints, follows dependencies to find downstream effects, and checks stored artifacts before reusing them.

## Run the workbench

Install Go 1.25 or newer and run this from the repository root.

~~~sh
go run . serve
~~~

Open [the local build workbench](http://127.0.0.1:8201/). Each built-in scenario runs on its own sample workspace and cache. The graph uppercases a note, builds metadata independently, combines both into a bundle, and counts the bundle's lines.

| Scenario | Built | Reused | Repaired | What the report shows |
|---|---:|---:|---:|---|
| Cold | 4 | 0 | 0 | A fresh cache produces all four outputs. |
| Warm | 0 | 4 | 0 | Identical inputs reuse all four outputs. |
| Edit | 3 | 1 | 0 | Changing the note rebuilds normalization, bundling, and line counting. Metadata keeps its cached output. |
| Corrupt | 0 | 3 | 1 | A damaged bundle cache entry is rebuilt. The correct bundle digest preserves the downstream line-count cache hit. |

Use `go run . demo edit` to print the same report as JSON. The other demo arguments are `cold`, `warm`, and `corrupt`.

## Build from your own manifest

Save this example as `pipeline.json` and put `notes.txt` in the workspace directory.

~~~json
{
  "tasks": [
    {"id": "normalize", "op": "upper", "inputs": ["notes.txt"], "needs": []},
    {"id": "report", "op": "lines", "inputs": [], "needs": ["normalize"]}
  ]
}
~~~

~~~sh
go run . build -manifest pipeline.json -root . -cache .buildgraph-cache
~~~

Run the command again to see cache hits, then update `notes.txt` to see both tasks rebuild. Input paths are relative to `-root`. Every task reads its declared input files first and then the dependency outputs in the declared order.

Each step in the JSON report includes a `key`. Use it to retrieve the verified output from the same cache.

~~~sh
go run . artifact -key TASK_KEY -cache .buildgraph-cache
~~~

| Operation | Output |
|---|---|
| `concat` | Input bytes in order |
| `upper` | Input bytes with ASCII lowercase letters converted to uppercase |
| `lines` | Decimal line count followed by a newline. A final unterminated line counts as one line. |

## Cache behavior

The engine topologically orders the dependency graph and rejects unknown dependencies and cycles. The SHA-256 fingerprint includes the engine format version, task ID, operation, and ordered input and dependency names and digests. Cache entries are stored at `<key>.json`. Reuse checks each artifact's digest and rebuilds a task if its stored result is damaged.

The loopback HTTP server exposes the built-in demo at `GET /api/demo?scenario=edit`. Its response includes the built, reused and repaired counts and the ordered task rows. The command-line build is the entry point for custom manifests.

One manifest supports up to 48 tasks, 256 input or dependency references and 256 KiB of configuration. Combined inputs and outputs are each limited to 1 MiB per task, and distinct source files to 8 MiB per build. The tool is designed for local deterministic transformations with three built-in operations.

## Checks

~~~sh
go test ./...
go vet ./...
node --check web/app.js
~~~

The tests cover repeat builds, downstream invalidation, artifact repair and invalid manifests. GitHub CI also exercises the build, demo and artifact commands and the loopback demo API.

[Engineering walkthrough](ENGINEERING.md) covers a reproducible comparison, the expected evidence, and the model boundary.
