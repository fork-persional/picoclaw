package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/tools"
)

const pendingWaveLinkDeleteTTL = 5 * time.Minute

type waveLinkDeleteScope struct {
	guildID string
	chatID  string
	userID  string
}

type waveLinkDeleteCall struct {
	name string
	ids  []int64
	bulk bool
}

type pendingWaveLinkDelete struct {
	turnID   string
	expires  time.Time
	registry *tools.ToolRegistry
	calls    []waveLinkDeleteCall
}

func waveLinkDeleteKey(in bus.InboundContext) (waveLinkDeleteScope, bool) {
	key := waveLinkDeleteScope{in.SpaceID, in.ChatID, strings.TrimPrefix(in.SenderID, "discord:")}
	return key, in.Channel == "discord" && key.chatID != "" && key.userID != ""
}

func blockedWaveLinkDelete(name string, arguments []byte, result *tools.ToolResult) (waveLinkDeleteCall, bool) {
	if result == nil || result.IsError || !strings.HasPrefix(name, "mcp_") {
		return waveLinkDeleteCall{}, false
	}
	var status struct {
		RequiresPIN bool `json:"blocked_requires_pin"`
	}
	if json.Unmarshal([]byte(result.ForLLM), &status) != nil || !status.RequiresPIN {
		return waveLinkDeleteCall{}, false
	}
	var args struct {
		ID     int64   `json:"audio_id"`
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"`
	}
	if json.Unmarshal(arguments, &args) != nil {
		return waveLinkDeleteCall{}, false
	}
	switch {
	case strings.HasSuffix(name, "_wl_delete_audio") && args.ID > 0:
		return waveLinkDeleteCall{name: name, ids: []int64{args.ID}}, true
	case strings.HasSuffix(name, "_wl_admin_bulk_audios") && args.Action == "delete" && len(args.IDs) > 0 && len(args.IDs) <= 200:
		for _, id := range args.IDs {
			if id <= 0 {
				return waveLinkDeleteCall{}, false
			}
		}
		return waveLinkDeleteCall{name: name, ids: args.IDs, bulk: true}, true
	default:
		return waveLinkDeleteCall{}, false
	}
}

func (al *AgentLoop) rememberWaveLinkDelete(ts *turnState, name string, arguments []byte, result *tools.ToolResult) bool {
	in := ts.opts.Dispatch.InboundContext
	if in == nil {
		return false
	}
	key, eligible := waveLinkDeleteKey(*in)
	if !eligible {
		return false
	}
	call, blocked := blockedWaveLinkDelete(name, arguments, result)
	if !blocked {
		return false
	}
	next := &pendingWaveLinkDelete{
		turnID: ts.turnID, registry: ts.agent.Tools, expires: time.Now().Add(pendingWaveLinkDeleteTTL),
		calls: []waveLinkDeleteCall{call},
	}
	if stored, ok := al.pendingWaveLinkDeletes.Load(key); ok {
		previous := stored.(*pendingWaveLinkDelete)
		if previous.turnID == ts.turnID && time.Now().Before(previous.expires) {
			for _, existing := range previous.calls {
				if existing.name == call.name && slices.Equal(existing.ids, call.ids) {
					return true
				}
			}
			next.calls = append(slices.Clone(previous.calls), call)
		}
		if !al.pendingWaveLinkDeletes.CompareAndSwap(key, previous, next) {
			return false
		}
	} else if _, loaded := al.pendingWaveLinkDeletes.LoadOrStore(key, next); loaded {
		return false
	}
	time.AfterFunc(time.Until(next.expires), func() { al.pendingWaveLinkDeletes.CompareAndDelete(key, next) })
	return true
}

func (al *AgentLoop) takeWaveLinkDelete(msg bus.InboundMessage) *pendingWaveLinkDelete {
	key, ok := waveLinkDeleteKey(msg.Context)
	if !ok || !msg.RootPINVerified {
		return nil
	}
	value, ok := al.pendingWaveLinkDeletes.LoadAndDelete(key)
	if !ok {
		return nil
	}
	pending := value.(*pendingWaveLinkDelete)
	if !time.Now().Before(pending.expires) {
		return nil
	}
	return pending
}

func (al *AgentLoop) resumeWaveLinkDelete(ctx context.Context, msg bus.InboundMessage) {
	pending := al.takeWaveLinkDelete(msg)
	if pending == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		in := msg.Context
		rows := make([]string, 0, len(pending.calls))
		for _, call := range pending.calls {
			args := map[string]any{"audio_id": call.ids[0]}
			if call.bulk {
				args = map[string]any{"action": "delete", "ids": call.ids}
			}
			result := pending.registry.ExecuteWithContext(ctx, call.name, args, in.Channel, in.ChatID, nil)
			var reply struct {
				Success bool `json:"success"`
				Data    struct {
					Updated *int `json:"updated"`
				} `json:"data"`
			}
			if result == nil || result.IsError || json.Unmarshal([]byte(result.ForLLM), &reply) != nil || !reply.Success {
				rows = append(rows, fmt.Sprintf("Audio %v: chưa xác nhận xóa thành công.", call.ids))
			} else if call.bulk && reply.Data.Updated != nil {
				rows = append(rows, fmt.Sprintf("Audio %v: WaveLink báo đã xóa %d/%d mục.", call.ids, *reply.Data.Updated, len(call.ids)))
			} else {
				rows = append(rows, fmt.Sprintf("Audio %v: WaveLink xác nhận thao tác xóa.", call.ids))
			}
		}
		replyCtx, cancelReply := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancelReply()
		_ = al.bus.PublishOutbound(replyCtx, bus.OutboundMessage{
			Channel: in.Channel, ChatID: in.ChatID, Context: in,
			Content: "Đã tiếp tục yêu cầu WaveLink sau khi xác thực PIN.\n" + strings.Join(rows, "\n"),
		})
	}()
}
