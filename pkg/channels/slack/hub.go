package slack

import (
	"context"
	"fmt"
	"strings"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/sipeed/picoclaw/pkg/channels/uibridge"
	"github.com/sipeed/picoclaw/pkg/logger"
)

func renderSlackCardBlocks(card uibridge.Card) ([]slack.Block, string) {
	var blocks []slack.Block
	if strings.TrimSpace(card.Title) != "" {
		blocks = append(blocks, slack.NewHeaderBlock(
			slack.NewTextBlockObject(slack.PlainTextType, truncateRunes(card.Title, 145), false, false),
		))
	}
	if len(card.Fields) > 0 {
		var fieldObjs []*slack.TextBlockObject
		for _, f := range card.Fields {
			fieldObjs = append(fieldObjs, slack.NewTextBlockObject(
				slack.MarkdownType, fmt.Sprintf("*%s*\n%s", f[0], f[1]), false, false,
			))
		}
		blocks = append(blocks, slack.NewSectionBlock(nil, fieldObjs, nil))
	}
	if strings.TrimSpace(card.Body) != "" {
		body := markdownToSlackMrkdwn(card.Body)
		for _, chunk := range splitSlackChunks(body, slackMaxSectionChars) {
			blocks = append(blocks, slack.NewSectionBlock(
				slack.NewTextBlockObject(slack.MarkdownType, chunk, false, false),
				nil, nil,
			))
		}
	}
	if len(card.Buttons) > 0 {
		var elems []slack.BlockElement
		for i, b := range card.Buttons {
			if i >= 5 {
				blocks = append(blocks, slack.NewActionBlock(fmt.Sprintf("fxz_row_%d", len(blocks)), elems...))
				elems = nil
			}
			btn := slack.NewButtonBlockElement(
				fmt.Sprintf("%s_%d", b.ActionID, i),
				b.Value,
				slack.NewTextBlockObject(slack.PlainTextType, truncateRunes(b.Label, 70), false, false),
			)
			if b.URL != "" {
				btn.WithURL(b.URL)
			} else if b.Style == "primary" {
				btn.WithStyle(slack.StylePrimary)
			} else if b.Style == "danger" {
				btn.WithStyle(slack.StyleDanger)
			}
			elems = append(elems, btn)
		}
		if len(elems) > 0 {
			blocks = append(blocks, slack.NewActionBlock(fmt.Sprintf("fxz_row_%d", len(blocks)), elems...))
		}
	}
	if strings.TrimSpace(card.Footer) != "" {
		blocks = append(blocks, slack.NewContextBlock("",
			slack.NewTextBlockObject(slack.MarkdownType, truncateRunes(card.Footer, 1500), false, false),
		))
	}
	return blocks, card.Title + "\n" + markdownToSlackMrkdwn(card.Body)
}

func (c *SlackChannel) postUICard(ctx context.Context, channelID, threadTS string, card uibridge.Card) error {
	if c.api == nil {
		return nil
	}
	blocks, fallback := renderSlackCardBlocks(card)
	opts := []slack.MsgOption{
		slack.MsgOptionText(fallback, false),
		slack.MsgOptionBlocks(blocks...),
	}
	if threadTS != "" {
		opts = append(opts, slack.MsgOptionTS(threadTS))
	}
	_, _, err := c.api.PostMessageContext(ctx, channelID, opts...)
	return err
}

func (c *SlackChannel) maybeHandleShortcut(channelID, threadTS, text string) bool {
	if !strings.HasPrefix(strings.TrimSpace(text), "/") {
		return false
	}
	card, handled := uibridge.HandleShortcut(c.ctx, text)
	if !handled {
		return false
	}
	if err := c.postUICard(c.ctx, channelID, threadTS, card); err != nil {
		logger.WarnCF("slack", "Failed sending UI card", map[string]any{"error": err.Error()})
	}
	return true
}

func (c *SlackChannel) handleInteractiveEvent(event socketmode.Event) {
	if event.Request != nil {
		c.socketClient.Ack(*event.Request)
	}
	cb, ok := event.Data.(slack.InteractionCallback)
	if !ok {
		return
	}
	channelID := cb.Channel.ID
	threadTS := cb.Message.ThreadTimestamp
	for _, act := range cb.ActionCallback.BlockActions {
		if act == nil || act.Value == "" {
			continue
		}
		if strings.HasPrefix(act.ActionID, "fxz_act") {
			card := uibridge.ExecuteAction(c.ctx, act.Value, "")
			blocks, fallback := renderSlackCardBlocks(card)
			if cb.Message.Timestamp != "" && channelID != "" && c.api != nil {
				_, _, _, err := c.api.UpdateMessageContext(
					c.ctx, channelID, cb.Message.Timestamp,
					slack.MsgOptionText(fallback, false),
					slack.MsgOptionBlocks(blocks...),
				)
				if err == nil {
					return
				}
			}
			_ = c.postUICard(c.ctx, channelID, threadTS, card)
			return
		}
	}
}

var _ = (*slackevents.MessageEvent)(nil)
