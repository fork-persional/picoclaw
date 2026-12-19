package agent

import (
	"context"
	"encoding/json"
	"github.com/sipeed/picoclaw/pkg/agent/adapters"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/tools"
)

func TestVerifiedPINConsumesOnlyMatchingPendingWaveLinkDelete(t *testing.T) {
	var loop AgentLoop
	inbound := bus.InboundContext{Channel: "discord", ChatID: "channel", SpaceID: "guild", SenderID: "owner"}
	key, ok := waveLinkDeleteKey(inbound)
	if !ok {
		t.Fatal("could not scope Discord request")
	}
	waiting := &pendingWaveLinkDelete{expires: time.Now().Add(time.Minute)}
	loop.pendingWaveLinkDeletes.Store(key, waiting)

	var textEvent bus.InboundMessage
	if err := json.Unmarshal([]byte(`{"RootPINVerified":true,"content":"đã nhập PIN"}`), &textEvent); err != nil {
		t.Fatal(err)
	}
	textEvent.Context = inbound
	if loop.takeWaveLinkDelete(textEvent) != nil {
		t.Fatal("a chat message cannot resume a privileged request")
	}
	for _, different := range []bus.InboundContext{
		{Channel: "discord", ChatID: "different", SpaceID: "guild", SenderID: "owner"},
		{Channel: "discord", ChatID: "channel", SpaceID: "different", SenderID: "owner"},
		{Channel: "discord", ChatID: "channel", SpaceID: "guild", SenderID: "someone-else"},
	} {
		if loop.takeWaveLinkDelete(bus.InboundMessage{Context: different, RootPINVerified: true}) != nil {
			t.Fatalf("verification consumed a request from a different scope: %+v", different)
		}
	}
	verified := bus.InboundMessage{Context: inbound, RootPINVerified: true}
	if loop.takeWaveLinkDelete(verified) != waiting || loop.takeWaveLinkDelete(verified) != nil {
		t.Fatal("verified request must be consumed exactly once")
	}
	loop.pendingWaveLinkDeletes.Store(key, &pendingWaveLinkDelete{expires: time.Now().Add(-time.Second)})
	if loop.takeWaveLinkDelete(verified) != nil {
		t.Fatal("expired request was resumed")
	}
}

func TestBlockedWaveLinkDeleteKeepsExplicitIDs(t *testing.T) {
	blocked := &tools.ToolResult{ForLLM: `{"blocked_requires_pin":true}`}
	call, ok := blockedWaveLinkDelete("mcp_fxz_wl_admin_bulk_audios", []byte(`{"action":"delete","ids":[545,546,547],"pin":"[redacted]","q":"ignored"}`), blocked)
	if !ok || !call.bulk || !slices.Equal(call.ids, []int64{545, 546, 547}) {
		t.Fatalf("unexpected pending action: %+v", call)
	}
	for _, args := range []string{`{"action":"delete","q":"all"}`, `{"action":"hide","ids":[545]}`, `{"action":"delete","ids":[0]}`} {
		if _, ok := blockedWaveLinkDelete("mcp_fxz_wl_admin_bulk_audios", []byte(args), blocked); ok {
			t.Fatalf("unsupported call was accepted: %s", args)
		}
	}
}

type recordingWaveLinkDelete struct {
	args chan map[string]any
}

func (*recordingWaveLinkDelete) Name() string               { return "mcp_fxz_wl_admin_bulk_audios" }
func (*recordingWaveLinkDelete) Description() string        { return "Record an audio deletion" }
func (*recordingWaveLinkDelete) Parameters() map[string]any { return nil }
func (tool *recordingWaveLinkDelete) Execute(_ context.Context, args map[string]any) *tools.ToolResult {
	tool.args <- args
	return tools.SilentResult(`{"success":true,"data":{"updated":3}}`)
}

func TestResumeWaveLinkDeleteExecutesScopedRequestAndReportsResult(t *testing.T) {
	msgBus := bus.NewMessageBus()
	loop := AgentLoop{bus: adapters.NewMessageBus(msgBus)}
	tool := &recordingWaveLinkDelete{args: make(chan map[string]any, 2)}
	registry := tools.NewToolRegistry()
	registry.Register(tool)
	in := bus.InboundContext{Channel: "discord", ChatID: "channel", SpaceID: "guild", SenderID: "owner"}
	ts := &turnState{turnID: "turn", agent: &AgentInstance{Tools: registry},
		opts: processOptions{Dispatch: DispatchRequest{InboundContext: &in}}}
	args := []byte(`{"action":"delete","ids":[545,546,547],"q":"must not be forwarded","pin":"must not be forwarded"}`)
	loop.rememberWaveLinkDelete(ts, tool.Name(), args, &tools.ToolResult{ForLLM: `{"blocked_requires_pin":true}`})
	verify := bus.InboundMessage{Context: in, RootPINVerified: true}
	loop.resumeWaveLinkDelete(t.Context(), verify)
	loop.resumeWaveLinkDelete(t.Context(), verify)
	select {
	case reply := <-msgBus.OutboundChan():
		if reply.Channel != in.Channel || reply.ChatID != in.ChatID || !strings.Contains(reply.Content, "3/3") {
			t.Fatalf("unexpected Discord response: %+v", reply)
		}
	case <-time.After(time.Second):
		t.Fatal("did not report the resumed result")
	}
	if len(tool.args) != 1 {
		t.Fatalf("wanted one tool execution, got %d", len(tool.args))
	}
	got := <-tool.args
	ids, ok := got["ids"].([]int64)
	if !ok || !slices.Equal(ids, []int64{545, 546, 547}) || got["action"] != "delete" || len(got) != 2 {
		t.Fatalf("resumed with unexpected args: %v", got)
	}
}
