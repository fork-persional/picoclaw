package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/sipeed/picoclaw/pkg/channels/uibridge"
	"github.com/sipeed/picoclaw/pkg/logger"
)

func renderFeishuCardJSON(card uibridge.Card) (string, error) {
	template := "blue"
	switch card.Color {
	case "green":
		template = "green"
	case "orange":
		template = "orange"
	case "red":
		template = "red"
	case "indigo":
		template = "indigo"
	}

	var elements []map[string]any
	if len(card.Fields) > 0 {
		var cols []map[string]any
		for _, f := range card.Fields {
			cols = append(cols, map[string]any{
				"tag":    "column",
				"width":  "weighted",
				"weight": 1,
				"elements": []map[string]any{
					{
						"tag":     "markdown",
						"content": fmt.Sprintf("**%s**\n%s", f[0], f[1]),
					},
				},
			})
		}
		elements = append(elements, map[string]any{
			"tag":              "column_set",
			"flex_mode":        "bisect",
			"background_style": "grey",
			"columns":          cols,
		})
	}
	if strings.TrimSpace(card.Body) != "" {
		elements = append(elements, map[string]any{
			"tag":     "markdown",
			"content": card.Body,
		})
	}
	if len(card.Buttons) > 0 {
		var btnCols []map[string]any
		for _, b := range card.Buttons {
			btnType := "default"
			if b.Style == "primary" {
				btnType = "primary"
			} else if b.Style == "danger" {
				btnType = "danger"
			}
			btn := map[string]any{
				"tag":  "button",
				"type": btnType,
				"text": map[string]any{
					"tag":     "plain_text",
					"content": b.Label,
				},
			}
			if b.URL != "" {
				btn["behaviors"] = []map[string]any{
					{"type": "open_url", "default_url": b.URL},
				}
			} else {
				btn["behaviors"] = []map[string]any{
					{
						"type": "callback",
						"value": map[string]any{
							"fxz_act": b.Value,
						},
					},
				}
			}
			btnCols = append(btnCols, map[string]any{
				"tag":      "column",
				"width":    "auto",
				"elements": []map[string]any{btn},
			})
		}
		elements = append(elements, map[string]any{
			"tag":                "column_set",
			"horizontal_align":   "left",
			"horizontal_spacing": "small",
			"columns":            btnCols,
		})
	}
	if strings.TrimSpace(card.Footer) != "" {
		elements = append(elements,
			map[string]any{"tag": "hr"},
			map[string]any{
				"tag":       "markdown",
				"content":   card.Footer,
				"text_size": "notation",
			},
		)
	}

	doc := map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"template": template,
			"title": map[string]any{
				"tag":     "plain_text",
				"content": card.Title,
			},
		},
		"body": map[string]any{
			"elements": elements,
		},
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (c *FeishuChannel) maybeHandleShortcut(ctx context.Context, chatID, text string) bool {
	if !strings.HasPrefix(strings.TrimSpace(text), "/") {
		return false
	}
	card, handled := uibridge.HandleShortcut(ctx, text)
	if !handled {
		return false
	}
	cardJSON, err := renderFeishuCardJSON(card)
	if err != nil {
		return false
	}
	if _, sendErr := c.sendCard(ctx, chatID, cardJSON); sendErr != nil {
		logger.WarnCF("feishu", "Failed sending interactive hub card", map[string]any{"error": sendErr.Error()})
		_, _ = c.sendText(ctx, chatID, stripMarkdownForPlainText(card.Title+"\n"+card.Body))
	}
	return true
}

func (c *FeishuChannel) handleCardAction(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	if event == nil || event.Event == nil || event.Event.Action == nil {
		return nil, nil
	}
	valMap := event.Event.Action.Value
	act, _ := valMap["fxz_act"].(string)
	act = strings.TrimSpace(act)
	if act == "" {
		return nil, nil
	}
	card := uibridge.ExecuteAction(ctx, act, "")
	cardJSON, err := renderFeishuCardJSON(card)
	if err != nil {
		return nil, err
	}
	var rawCard map[string]any
	if err := json.Unmarshal([]byte(cardJSON), &rawCard); err != nil {
		return nil, err
	}
	return &callback.CardActionTriggerResponse{
		Toast: &callback.Toast{
			Type:    "info",
			Content: "Đã cập nhật: " + card.Title,
		},
		Card: &callback.Card{
			Type: "raw",
			Data: rawCard,
		},
	}, nil
}

var _ = (*larkim.P2MessageReceiveV1)(nil)
