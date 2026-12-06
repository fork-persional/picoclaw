package agent

import (
	"context"
	"sync"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type modelSeqMockProvider struct {
	mu      sync.Mutex
	calls   []string
	replies map[string]string
}

func (m *modelSeqMockProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	tools []providers.ToolDefinition,
	model string,
	options map[string]any,
) (*providers.LLMResponse, error) {
	m.mu.Lock()
	m.calls = append(m.calls, model)
	reply := m.replies[model]
	m.mu.Unlock()
	return &providers.LLMResponse{
		Content:      reply,
		FinishReason: "stop",
	}, nil
}

func (m *modelSeqMockProvider) GetDefaultModel() string { return "primary-model" }

func TestAgentLoop_EmptyCandidateResponseTriggersModelFallback(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Workspace:         tmpDir,
				ModelName:         "primary-model",
				ModelFallbacks:    []string{"fallback-model"},
				MaxTokens:         4096,
				MaxToolIterations: 3,
			},
		},
	}

	msgBus := bus.NewMessageBus()
	provider := &modelSeqMockProvider{
		replies: map[string]string{
			"primary-model":  "",
			"fallback-model": "recovered from fallback model",
		},
	}
	al := NewAgentLoop(cfg, msgBus, provider)

	resp, err := al.ProcessDirectWithChannel(context.Background(), "hello", "empty-fallback", "test", "chat1")
	if err != nil {
		t.Fatalf("ProcessDirectWithChannel failed: %v", err)
	}
	if resp != "recovered from fallback model" {
		t.Fatalf("response = %q, want %q", resp, "recovered from fallback model")
	}
	if len(provider.calls) < 2 || provider.calls[0] != "primary-model" || provider.calls[1] != "fallback-model" {
		t.Fatalf("expected calls [primary-model fallback-model], got %v", provider.calls)
	}
}
