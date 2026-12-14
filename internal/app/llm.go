package app

import (
	"context"
	"fmt"
	"os"
	"strings"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/nuulab/goflow/pkg/llm"

	"github.com/nuulab/goflow/internal/config"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/llm/anthropic"
	"github.com/nuulab/goflow/pkg/llm/gemini"
	"github.com/nuulab/goflow/pkg/llm/openai"
)

// LLMConfig selects a chat model. Every field is optional.
type LLMConfig struct {
	// Provider selects a name from config.ValidProviders. An empty value
	// checks OpenAI, Anthropic and Gemini credentials in that order.
	Provider string
	// Model overrides the provider's default model.
	Model string
	// APIKey overrides the provider's environment variable.
	APIKey string
	// BaseURL overrides the provider endpoint.
	BaseURL string
}

// ErrNoLLM is returned by NewLLM when no provider or API key is configured.
var ErrNoLLM = fmt.Errorf("no LLM provider configured (set OPENAI_API_KEY, ANTHROPIC_API_KEY or GEMINI_API_KEY, or llm.provider and llm.api_key)")

// NewLLM builds a chat model from cfg and the environment. It returns the
// model and the normalized provider name.
func NewLLM(cfg LLMConfig) (core.LLM, string, error) {
	provider := config.NormalizeProvider(cfg.Provider)
	if provider == "" {
		switch {
		case cfg.APIKey != "":
			return nil, "", fmt.Errorf("llm.api_key is set but llm.provider is not")
		case os.Getenv("OPENAI_API_KEY") != "":
			provider = "openai"
		case os.Getenv("ANTHROPIC_API_KEY") != "":
			provider = "anthropic"
		case gemini.APIKeyFromEnv() != "":
			provider = "gemini"
		default:
			return nil, "", ErrNoLLM
		}
	}

	key := strings.TrimSpace(cfg.APIKey)
	switch provider {
	case "ollama", "responses", "bedrock":
		if cfg.Model == "" {
			return nil, provider, fmt.Errorf("%s needs llm.model", provider)
		}
		c := &llm.Native{Provider: provider, BaseURL: cfg.BaseURL, Model: cfg.Model, APIKey: key}
		if provider == "bedrock" {
			aws, err := awsconfig.LoadDefaultConfig(context.Background())
			if err != nil {
				return nil, provider, err
			}
			c.AWS = aws
		}
		if provider == "responses" {
			c.APIKey = orDefault(key, os.Getenv("OPENAI_API_KEY"))
			if c.APIKey == "" {
				return nil, provider, fmt.Errorf("set OPENAI_API_KEY")
			}
		}
		return c, provider, nil
	case "azure":
		key = orDefault(key, os.Getenv("AZURE_OPENAI_API_KEY"))
		base := orDefault(cfg.BaseURL, os.Getenv("AZURE_OPENAI_ENDPOINT"))
		if key == "" || base == "" || cfg.Model == "" {
			return nil, provider, fmt.Errorf("Azure needs endpoint, deployment and API key")
		}
		return openai.New(key, openai.WithAzure(base, cfg.Model, os.Getenv("AZURE_OPENAI_API_VERSION"))), provider, nil
	case "groq", "deepseek", "xai", "mistral", "together", "perplexity", "cohere":
		c, err := llm.NewPreset(provider, key, cfg.Model, cfg.BaseURL)
		if err != nil {
			return nil, provider, err
		}
		return c, provider, nil
	case "openrouter":
		key = orDefault(key, os.Getenv("OPENROUTER_API_KEY"))
		if key == "" || cfg.Model == "" {
			return nil, provider, fmt.Errorf("OpenRouter needs model and API key")
		}
		return openai.New(key, openai.WithBaseURL(orDefault(cfg.BaseURL, "https://openrouter.ai/api/v1")), openai.WithModel(cfg.Model)), provider, nil
	case "vertex":
		key = orDefault(key, os.Getenv("GOOGLE_OAUTH_ACCESS_TOKEN"))
		if key == "" || cfg.BaseURL == "" {
			return nil, provider, fmt.Errorf("Vertex needs publisher base URL and OAuth access token")
		}
		return gemini.New(key, gemini.WithVertex(cfg.BaseURL), gemini.WithModel(cfg.Model)), provider, nil
	case "openai":
		if key == "" {
			key = os.Getenv("OPENAI_API_KEY")
		}
		if key == "" {
			return nil, provider, fmt.Errorf("OPENAI_API_KEY is not set")
		}
		baseURL := cfg.BaseURL
		if baseURL == "" {
			baseURL = os.Getenv("OPENAI_BASE_URL")
		}
		return openai.New(key, openai.WithModel(cfg.Model), openai.WithBaseURL(baseURL)), provider, nil
	case "anthropic":
		if key == "" {
			key = os.Getenv("ANTHROPIC_API_KEY")
		}
		if key == "" {
			return nil, provider, fmt.Errorf("ANTHROPIC_API_KEY is not set")
		}
		opts := []anthropic.Option{}
		if cfg.Model != "" {
			opts = append(opts, anthropic.WithModel(cfg.Model))
		}
		if cfg.BaseURL != "" {
			opts = append(opts, anthropic.WithBaseURL(cfg.BaseURL))
		}
		return anthropic.New(key, opts...), provider, nil
	case "gemini":
		if key == "" {
			key = gemini.APIKeyFromEnv()
		}
		if key == "" {
			return nil, provider, fmt.Errorf("GEMINI_API_KEY (or GOOGLE_API_KEY) is not set")
		}
		opts := []gemini.Option{gemini.WithBaseURL(cfg.BaseURL)}
		if cfg.Model != "" {
			opts = append(opts, gemini.WithModel(cfg.Model))
		}
		return gemini.New(key, opts...), provider, nil
	default:
		return nil, provider, fmt.Errorf("%w %q (use one of %s)", config.ErrUnknownProvider, cfg.Provider, strings.Join(config.ValidProviders, ", "))
	}
}

// StubLLM answers every request with a fixed final answer. Servers use it
// when no provider is configured so the API still starts.
type StubLLM struct{}

const stubAnswer = `{"action": "final_answer", "action_input": "This is a stub LLM. Configure OPENAI_API_KEY, ANTHROPIC_API_KEY or GEMINI_API_KEY."}`

func (StubLLM) Generate(context.Context, string, ...core.Option) (string, error) {
	return stubAnswer, nil
}

func (StubLLM) GenerateChat(context.Context, []core.Message, ...core.Option) (string, error) {
	return stubAnswer, nil
}

func (StubLLM) Stream(context.Context, string, ...core.Option) (<-chan string, error) {
	ch := make(chan string, 1)
	ch <- stubAnswer
	close(ch)
	return ch, nil
}

func (s StubLLM) StreamChat(ctx context.Context, _ []core.Message, opts ...core.Option) (<-chan string, error) {
	return s.Stream(ctx, "", opts...)
}

func (StubLLM) CountTokens(_ context.Context, text string) (int, error) { return len(text) / 4, nil }
