package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/connect"
	"github.com/nuulab/goflow/pkg/harness"
	"github.com/nuulab/goflow/pkg/memory"
	"github.com/nuulab/goflow/pkg/version"
	"github.com/nuulab/goflow/pkg/workspace"
	client "github.com/nuulab/goflow/sdk/go"
)

// OpenAPI generates the public client contract from the Go wire types.
func OpenAPI() ([]byte, error) {
	type obj = map[string]any
	schemas := obj{}
	for name, v := range map[string]any{
		"Health": client.Health{}, "Agent": AgentInfo{}, "CreateAgent": CreateAgentRequest{}, "Agents": struct {
			Agents []AgentInfo `json:"agents"`
		}{},
		"Generate": aiGenerateAPIRequest{}, "Generation": client.Generation{}, "Workflow": WorkflowRecord{}, "Webhooks": struct {
			Webhooks []client.Webhook `json:"webhooks"`
		}{},
		"Job": JobRecord{}, "Enqueue": EnqueueRequest{}, "Harness": harness.SessionStatus{}, "NewSession": harness.CreateSessionRequest{},
		"WorkspaceSession": workspace.Session{}, "HarnessTurn": harness.TurnResult{},
		"Prompt": struct {
			Text string `json:"text"`
		}{},
		"WorkspaceRun": struct {
			Message   string `json:"message"`
			SessionID string `json:"session_id,omitempty"`
			Principal string `json:"principal,omitempty"`
		}{},
		"WorkspaceResult": struct {
			SessionID string `json:"session_id"`
			Turn      any    `json:"turn"`
		}{},
		"Connector": connect.Connector{}, "Installation": connect.Installation{},
		"Embed": struct {
			Model      string   `json:"model,omitempty"`
			Value      string   `json:"value,omitempty"`
			Values     []string `json:"values,omitempty"`
			Dimensions int      `json:"dimensions,omitempty"`
		}{},
		"Embedding": ai.EmbedResult{}, "Embeddings": ai.EmbedManyResult{},
		"MemoryResult": memory.AddResult{}, "Memory": memory.Item{}, "AddMemory": memory.AddRequest{}, "Error": struct {
			Error string `json:"error"`
		}{},
	} {
		schema, err := jsonschema.ForType(reflect.TypeOf(v), &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[time.Time](): {Type: "string", Format: "date-time"}, reflect.TypeFor[json.RawMessage](): {}, reflect.TypeFor[any](): {},
		}})
		if err != nil {
			return nil, err
		}
		if name == "Enqueue" {
			schema.Required = nil
		}
		if name == "Connector" {
			schema.Properties["ref"] = &jsonschema.Schema{Type: "string"}
		}
		schema.AdditionalProperties = nil
		schemas[name] = schema
	}
	ref := func(name string) obj { return obj{"$ref": "#/components/schemas/" + name} }
	content := func(schema obj) obj { return obj{"application/json": obj{"schema": schema}} }
	paths := map[string]obj{}
	for _, route := range []struct{ method, path, id, body, status, result string }{
		{"get", "/health", "health", "", "200", "Health"}, {"get", "/ready", "ready", "", "200", "Health"},
		{"get", "/api/agents", "listAgents", "", "200", "Agents"}, {"post", "/api/agents", "createAgent", "CreateAgent", "201", "Agent"},
		{"get", "/api/agents/{id}", "agent", "", "200", "Agent"}, {"get", "/api/workflows", "workflows", "", "200", "[]Workflow"},
		{"get", "/api/webhooks", "webhooks", "", "200", "Webhooks"}, {"post", "/api/ai/generate", "generate", "Generate", "200", "Generation"},
		{"post", "/api/gateway/generate", "gatewayGenerate", "Generate", "200", "Generation"},
		{"post", "/api/queue/enqueue", "enqueue", "Enqueue", "201", "Job"},
		{"get", "/api/harness/sessions", "sessions", "", "200", "sessions:Harness"}, {"post", "/api/harness/sessions", "createSession", "NewSession", "201", "Harness"},
		{"get", "/api/harness/sessions/{id}", "getSession", "", "200", "Harness"},
		{"get", "/api/memory/memories", "memories", "", "200", "results:Memory"}, {"get", "/api/memory/memories/{id}", "memory", "", "200", "Memory"},
		{"get", "/api/workspace/sessions/{id}", "workspaceSession", "", "200", "WorkspaceSession"},
		{"post", "/api/workspace/run", "runWorkspace", "WorkspaceRun", "200", "WorkspaceResult"},
		{"post", "/api/harness/sessions/{id}/prompt", "promptSession", "Prompt", "200", "HarnessTurn"},
		{"post", "/api/memory/memories", "addMemory", "AddMemory", "200", "MemoryResult"},
		{"get", "/api/connect/connectors", "connectors", "", "200", "[]Connector"},
		{"get", "/api/connect/installations", "installations", "", "200", "[]Installation"},
		{"post", "/api/ai/embed", "embed", "Embed", "200", "Embedding"},
		{"get", "/api/workspace/sessions", "workspaceSessions", "", "200", "sessions:string"},
	} {
		if paths[route.path] == nil {
			paths[route.path] = obj{}
		}
		result := ref(route.result)
		if route.id == "embed" {
			result = obj{"oneOf": []obj{ref("Embedding"), ref("Embeddings")}}
		}
		if strings.HasPrefix(route.result, "[]") {
			result = obj{"type": "array", "items": ref(route.result[2:])}
		}
		if key, typ, ok := strings.Cut(route.result, ":"); ok {
			item := ref(typ)
			if typ == "string" {
				item = obj{"type": "string"}
			}
			result = obj{"type": "object", "required": []string{key}, "properties": obj{key: obj{"type": "array", "items": item}}}
		}
		op := obj{"operationId": route.id, "responses": obj{route.status: obj{"description": "Success", "content": content(result)}, "default": obj{"description": "Request failed", "content": content(ref("Error"))}}}
		if route.path == "/health" || route.path == "/ready" {
			op["security"] = []obj{}
		}
		if route.body != "" {
			op["requestBody"] = obj{"required": route.body != "NewSession" && route.body != "CreateAgent", "content": content(ref(route.body))}
		}
		if strings.Contains(route.path, "{id}") {
			op["parameters"] = []obj{{"name": "id", "in": "path", "required": true, "schema": obj{"type": "string"}}}
		}
		if route.id == "listAgents" || route.id == "workflows" {
			var params []obj
			for _, k := range []string{"q", "status", "offset", "limit"} {
				typ := "string"
				if k == "limit" || k == "offset" {
					typ = "integer"
				}
				params = append(params, obj{"in": "query", "name": k, "schema": obj{"type": typ}})
			}
			op["parameters"] = params
		}
		paths[route.path][route.method] = op
	}
	return json.MarshalIndent(obj{"openapi": "3.1.0", "info": obj{"title": "GoFlow client API", "version": version.Release}, "paths": paths, "components": obj{"schemas": schemas, "securitySchemes": obj{"bearer": obj{"type": "http", "scheme": "bearer"}}}, "security": []obj{{"bearer": []string{}}}}, "", "  ")
}
