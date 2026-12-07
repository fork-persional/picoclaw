package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func formatProcessingError(err error) string {
	return formatProcessingErrorForChannel(err, "", "")
}

func formatProcessingErrorForChannel(err error, channel, botName string) string {
	if err == nil {
		return ""
	}

	if kind, ok := providers.ClassifyAuthError(err); ok {
		return fmt.Sprintf(
			"Error processing message: %s\n\nOriginal error:\n%s",
			authErrorFriendlyMessage(kind),
			err.Error(),
		)
	}

	if isDisconnectError(err) && strings.TrimSpace(channel) != "" {
		return channels.FormatDisconnectFallbackMessage(channel, botName)
	}

	return fmt.Sprintf("Error processing message: %v", err)
}

func isDisconnectError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return containsAnySubstr(
		lower,
		"connection refused", "connection reset", "broken pipe", "unexpected eof",
		"i/o timeout", "context deadline exceeded", "no such host",
		"502 bad gateway", "503 service unavailable", "504 gateway timeout",
		"transport is closing", "server closed",
	)
}

func authErrorFriendlyMessage(kind providers.AuthErrorKind) string {
	switch kind {
	case providers.AuthErrorInvalidAPIKey:
		return "Authentication failed: the API key appears to be invalid. Check the API key configured for this model or provider."
	case providers.AuthErrorMissingAPIKey:
		return "Authentication failed: no API key is configured for this model or provider. Add an API key in the model settings or config."
	case providers.AuthErrorExpiredToken:
		return "Authentication failed: the saved login or token appears to be expired. Re-authenticate the provider."
	default:
		return "Authentication failed: check the API key, token, OAuth login, or provider permissions for this model."
	}
}
