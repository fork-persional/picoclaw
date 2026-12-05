package discord

import "testing"

func TestContainsSensitiveSecret(t *testing.T) {
	positives := []string{
		"pin=123456",
		"PIN: 654321",
		"password=mysecret",
		"Mật khẩu: abc12345",
		"client_secret=GOCSPX-abcdef123456",
		"gho_1234567890abcdef123456",
		"ATATT3000000000000000000",
	}
	for _, s := range positives {
		if !containsSensitiveSecret(s) {
			t.Fatalf("expected secret match for %q", s)
		}
	}

	negatives := []string{
		"/np-unlock",
		"/vps-start stack=memostack",
		"Khởi động lại memostack và wavelink giúp tôi",
		"Kiểm tra tình trạng RAM và 3 tunnel",
		"port 17880 đang chạy bình thường",
	}
	for _, s := range negatives {
		if containsSensitiveSecret(s) {
			t.Fatalf("unexpected false positive secret match for %q", s)
		}
	}
}
