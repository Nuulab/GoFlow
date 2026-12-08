#!/usr/bin/env bash
# Builds/installs every benchmark runner in its own isolated environment, runs
# them all and writes results/<date>-<os>-<cpu>.json. See README.md.
#
#   ./run.sh                 # full run (200 iterations x 3 repetitions)
#   ./run.sh --quick         # smoke run (30 iterations x 1 repetition)
#   ./run.sh --only goflow,eino
#   ./run.sh --no-setup      # reuse existing builds/installs
#
# Requirements: Go (>= the version in */go.mod), Node.js + npm, Python 3.11+
# (python3.14 preferred; override with PYTHON=/path/to/python).
set -euo pipefail

cd "$(dirname "$0")"
BENCH="$(pwd)"

ITERS=200 WARMUP=50 REPS=3 COLD=15 ONLY="" SETUP=1 OUT=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --quick) ITERS=30 WARMUP=5 REPS=1 COLD=3 ;;
    --only) ONLY="$2"; shift ;;
    --no-setup) SETUP=0 ;;
    --iters) ITERS="$2"; shift ;;
    --reps) REPS="$2"; shift ;;
    --out) OUT="$2"; shift ;;
    *) echo "unknown flag: $1" >&2; exit 2 ;;
  esac
  shift
done

want() { [[ -z "$ONLY" || ",$ONLY," == *",$1,"* ]]; }

# exFAT/network volumes on macOS sprout AppleDouble "._*" files that break
# Go, npm and pip metadata. Harmless elsewhere.
clean_appledouble() { find "$1" -name '._*' -delete 2>/dev/null || true; }

PYTHON="${PYTHON:-$(command -v python3.14 || command -v python3)}"

if [[ $SETUP == 1 ]]; then
  for r in goflow eino langchaingo; do
    want "$r" || continue
    echo "[setup] $r: go build" >&2
    clean_appledouble "$BENCH/$r"
    mkdir -p "$r/bin"
    # goflow builds the repository's working tree via a replace directive;
    # -mod=mod tolerates go.sum drift while the root module changes.
    (cd "$r" && GOFLAGS=-mod=mod go build -trimpath -o "bin/$r-bench" . \
             && GOFLAGS=-mod=mod go build -trimpath -ldflags='-s -w' -o "bin/$r-bench-stripped" .)
  done
  if want vercel-ai; then
    echo "[setup] vercel-ai: npm ci" >&2
    clean_appledouble "$BENCH/vercel-ai"
    (cd vercel-ai && npm ci --no-audit --no-fund --loglevel=error)
    clean_appledouble "$BENCH/vercel-ai"
  fi
  if want langgraph; then
    echo "[setup] langgraph: venv + pip (hash-locked) using $PYTHON" >&2
    if [[ ! -x langgraph/.venv/bin/python ]]; then
      "$PYTHON" -m venv langgraph/.venv
    fi
    clean_appledouble "$BENCH/langgraph"
    langgraph/.venv/bin/python -m pip install -q --disable-pip-version-check \
      --no-deps --require-hashes -r langgraph/requirements.txt
    clean_appledouble "$BENCH/langgraph"
  fi
fi

python3 -I "$BENCH/harness.py" --iters "$ITERS" --warmup "$WARMUP" --reps "$REPS" --cold "$COLD" ${ONLY:+--only "$ONLY"} ${OUT:+--out "$OUT"}
