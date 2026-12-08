// Package laya is the decision service for a software factory's small
// judgment calls: is this command risky, will this checkpoint change a
// screen, is this review finding blocking. It advises; it never passes or
// fails a gate, and every question falls back to its safe answer unless it
// is enabled and its answer clears the question's threshold.
//
// Its REST API: POST /v1/decide, POST /v1/decide/batch, GET /v1/catalogue,
// GET /v1/version and GET /healthz, with the versioned question catalogue
// (factory/laya/questions/<area>.yaml, validated against
// laya-question.schema.json and the stakes registry, which is Go code).
//
// There is no in-process ONNX runtime: Go has no pure-Go one, so running an
// exported model in process would mean cgo, a native onnxruntime library per
// platform and a tokenizer port. Everything around the forward pass
// (rendering, calibration, thresholds, stakes, routing, caching, logging) is
// Go, and the forward pass sits behind the Backend interface:
//
//   - RulesBackend: deterministic rules, offline, the default. Conservative
//     by design: it only reaches the 0.9 tier in the safe direction.
//   - ModelBackend: any core.ToolLLM with strict JSON output: a pkg/gateway
//     routed model, or a local model through pkg/llm/openai pointed at an
//     OpenAI-compatible endpoint (Ollama, llama.cpp server, vLLM).
//   - Your own: implement Backend (Runtime, ModelVersion, Predict) to run an
//     ONNX export through cgo, or call a Python sidecar.
//
// Predictions are cached by question and input hash (Cache), and every
// answer, acted on or not, can be logged as a labelling candidate
// (DecisionLog, JSONLLog).
package laya
