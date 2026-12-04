package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type testIssuer struct {
	key *ecdsa.PrivateKey
	kid string
	srv *httptest.Server
}

func newTestIssuer(t *testing.T) *testIssuer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	is := &testIssuer{key: k, kid: "k1"}
	is.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b64 := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
		x, y := make([]byte, 32), make([]byte, 32)
		k.PublicKey.X.FillBytes(x)
		k.PublicKey.Y.FillBytes(y)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "EC", "crv": "P-256", "kid": is.kid, "alg": "ES256", "use": "sig", "x": b64(x), "y": b64(y)}}})
	}))
	t.Cleanup(is.srv.Close)
	return is
}

func (is *testIssuer) token(t *testing.T, sub, aud string, exp time.Time, key *ecdsa.PrivateKey, kid string) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"sub": sub, "aud": []string{aud}, "exp": exp.Unix(), "iat": time.Now().Unix()})
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerifyGoodJWT(t *testing.T) {
	is := newTestIssuer(t)
	v := &Verifier{JWKSURL: is.srv.URL, Audience: "sf-model-gateway", HTTP: is.srv.Client()}
	c, err := v.Verify(context.Background(), is.token(t, "actor/sf-factory/s-cc-abc123", "sf-model-gateway", time.Now().Add(time.Hour), is.key, is.kid))
	if err != nil {
		t.Fatal(err)
	}
	if c != (Claims{Sub: "actor/sf-factory/s-cc-abc123", Atespace: "sf-factory", Actor: "s-cc-abc123"}) {
		t.Fatalf("got %+v", c)
	}
}

func TestVerifyRejectsBadTokens(t *testing.T) {
	is := newTestIssuer(t)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	v := &Verifier{JWKSURL: is.srv.URL, Audience: "sf-model-gateway", HTTP: is.srv.Client()}
	cases := map[string]string{
		"wrong audience": is.token(t, "actor/sf-factory/a", "someone-else", time.Now().Add(time.Hour), is.key, is.kid),
		"expired":        is.token(t, "actor/sf-factory/a", "sf-model-gateway", time.Now().Add(-time.Minute), is.key, is.kid),
		"unknown key":    is.token(t, "actor/sf-factory/a", "sf-model-gateway", time.Now().Add(time.Hour), other, "k2"),
		"wrong signer":   is.token(t, "actor/sf-factory/a", "sf-model-gateway", time.Now().Add(time.Hour), other, is.kid),
		"not an actor":   is.token(t, "user:alice", "sf-model-gateway", time.Now().Add(time.Hour), is.key, is.kid),
		"placeholder":    "placeholder-not-a-secret",
	}
	for name, tok := range cases {
		if _, err := v.Verify(context.Background(), tok); err == nil {
			t.Errorf("%s: Verify succeeded, want error", name)
		}
	}
}
