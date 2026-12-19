package discord

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestRecommendedCommandButtons(t *testing.T) {
	content := "Vui lòng dùng lệnh `/sec-verify-pin` (popup ẩn).\n" +
		"Hãy chạy `/wl-connect` rồi mở lại `/wl-connect`.\n" +
		"Hãy chạy `/not-registered`."
	rows := recommendedCommandButtons(content)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	buttons := rows[0].(discordgo.ActionsRow).Components
	if len(buttons) != 2 {
		t.Fatalf("buttons = %v", buttons)
	}
	if btn := buttons[0].(discordgo.Button); btn.Label != "Xác thực PIN" || btn.CustomID != commandButtonPrefix+"sec-verify-pin" {
		t.Fatalf("unexpected PIN button: %+v", btn)
	}
	if btn := buttons[1].(discordgo.Button); btn.CustomID != commandButtonPrefix+"wl-connect" {
		t.Fatalf("unexpected WaveLink button: %+v", btn)
	}
	for _, text := range []string{
		"Đã xác thực bằng /sec-verify-pin.",
		"Hãy mở https://example.com/sec-verify-pin.",
		"Hãy chạy /sec-verify-pin-extra.",
		"```text\nVui lòng dùng /sec-verify-pin.\n```",
	} {
		if got := recommendedCommandButtons(text); got != nil {
			t.Fatalf("plain text produced a button: %q (%v)", text, got)
		}
	}
}

type commandButtonTransport func(*http.Request) (*http.Response, error)

func (f commandButtonTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestPINCommandButtonOpensExistingModal(t *testing.T) {
	session, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Type int `json:"type"`
		Data struct {
			CustomID string `json:"custom_id"`
		} `json:"data"`
	}
	session.Client = &http.Client{Transport: commandButtonTransport(func(r *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	channel := &DiscordChannel{session: session}
	interaction := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID: "test", Token: "test", Type: discordgo.InteractionMessageComponent,
		Data: discordgo.MessageComponentInteractionData{CustomID: commandButtonPrefix + "sec-verify-pin"},
	}}
	channel.handleComponentInteraction(session, interaction, &discordgo.User{ID: "owner"})
	if reply.Type != int(discordgo.InteractionResponseModal) || reply.Data.CustomID != modalSecVerifyPIN {
		t.Fatalf("unexpected Discord response: %+v", reply)
	}
}
