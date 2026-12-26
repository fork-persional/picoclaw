package agent

import (
	"encoding/json"
	"fmt"
)

// scheduledWaveLinkReply uses only confirmed tool counters for notifications.
func scheduledWaveLinkReply(content string, toolFailed bool) string {
	var report struct {
		Status   string   `json:"status"`
		Skipped  string   `json:"skipped"`
		Imported int      `json:"imported_count"`
		Pending  int      `json:"pending_remaining"`
		Failed   int      `json:"failed_count"`
		Scanned  int      `json:"playlists_scanned"`
		Errors   []string `json:"playlist_errors"`
		Warnings []string `json:"coverage_warnings"`
	}
	const unknown = "Chưa xác nhận được kết quả đồng bộ định kỳ WaveLink. Bấm /yt-sync để thử lại."
	if toolFailed || json.Unmarshal([]byte(content), &report) != nil {
		return unknown
	}
	if report.Skipped != "" || report.Status == "busy" {
		return ""
	}

	var heading string
	switch {
	case report.Status == "timed_out":
		heading = "Lượt đồng bộ định kỳ WaveLink hết thời gian. Đây là phần đã xác nhận."
	case report.Status == "failed":
		heading = "Lượt đồng bộ định kỳ WaveLink chưa hoàn tất."
	case report.Status == "partial" || report.Failed > 0 || len(report.Errors) > 0 || len(report.Warnings) > 0:
		heading = "Đồng bộ định kỳ WaveLink mới xác nhận được một phần."
	case report.Imported > 0 || report.Pending > 0:
		heading = "Kết quả lượt đồng bộ định kỳ WaveLink."
	case report.Status == "completed" || report.Status == "no_sources" || report.Scanned > 0:
		return ""
	default:
		return unknown
	}
	return fmt.Sprintf("%s\nĐã nhập **%d** · Đã biết đang chờ **%d** · Lỗi nhập **%d** · Lỗi nguồn **%d** · Cảnh báo phạm vi **%d**.\nBấm /yt-sync để chạy lượt khác.",
		heading, report.Imported, report.Pending, report.Failed, len(report.Errors), len(report.Warnings))
}
