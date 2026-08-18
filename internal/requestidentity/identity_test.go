package requestidentity

import (
	"net/http"
	"strings"
	"testing"
)

func TestFromHeadersRequiresCredentialPair(t *testing.T) {
	headers := http.Header{}
	headers.Set(HeaderUsername, "ada")
	if _, _, err := FromHeaders(headers); err == nil || !strings.Contains(err.Error(), HeaderToken) {
		t.Fatalf("error = %v, want missing token error", err)
	}
}

func TestFromHeadersReturnsTrimmedIdentity(t *testing.T) {
	headers := http.Header{}
	headers.Set(HeaderUsername, " ada ")
	headers.Set(HeaderToken, " token ")
	identity, ok, err := FromHeaders(headers)
	if err != nil {
		t.Fatalf("FromHeaders returned error: %v", err)
	}
	if !ok || identity.Username != "ada" || identity.Token != "token" {
		t.Fatalf("identity = %#v, ok = %v", identity, ok)
	}
}
