package fleet

import "testing"

func TestEnrollmentTokenRoundTrip(t *testing.T) {
	token, err := GenerateEnrollmentToken()
	if err != nil {
		t.Fatalf("GenerateEnrollmentToken() error = %v", err)
	}
	if len(token) != 43 {
		t.Fatalf("GenerateEnrollmentToken() length = %d, want 43", len(token))
	}

	hash, err := HashEnrollmentToken(token)
	if err != nil {
		t.Fatalf("HashEnrollmentToken() error = %v", err)
	}
	if !VerifyEnrollmentToken(token, hash) {
		t.Fatal("VerifyEnrollmentToken() rejected the matching token")
	}
	if VerifyEnrollmentToken(token+"x", hash) {
		t.Fatal("VerifyEnrollmentToken() accepted a modified token")
	}
}

func TestHashEnrollmentTokenRejectsMalformedValues(t *testing.T) {
	for _, token := range []string{"", "short", "!!!!", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="} {
		if _, err := HashEnrollmentToken(token); err == nil {
			t.Errorf("HashEnrollmentToken(%q) unexpectedly succeeded", token)
		}
	}
}
