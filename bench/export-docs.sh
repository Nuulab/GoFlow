#!/usr/bin/env bash
# Copies a results file (default: the newest in results/) to the docs site as
# docs/lib/bench-results.json, dropping the per-repetition raw runs.
#   ./export-docs.sh [results/<file>.json]
set -euo pipefail
cd "$(dirname "$0")"
SRC="${1:-$(ls -1 results/*.json | sort | tail -n 1)}"
python3 -I - "$SRC" ../docs/lib/bench-results.json <<'PY'
import json, sys
src, dst = sys.argv[1], sys.argv[2]
doc = json.load(open(src))
doc["source_file"] = "bench/" + src
for fw in doc["frameworks"].values():
    fw.pop("raw_runs", None)
    if "coldstart" in fw:
        fw["coldstart"].pop("samples", None)
open(dst, "w").write(json.dumps(doc, indent=2) + "\n")
print(f"wrote {dst} from {src}")
PY
