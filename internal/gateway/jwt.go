package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Claims identify the calling actor: sub is "actor/<atespace>/<actor>".
type Claims struct{ Sub, Atespace, Actor string }

// Verifier checks actor JWTs minted by Agent Substrate against the issuer's JWKS.
type Verifier struct {
	JWKSURL, Audience string
	HTTP              *http.Client

	mu      sync.Mutex
	keys    map[string]any
	fetched time.Time
}

const (
	jwksTTL        = 10 * time.Minute
	jwksMinRefetch = 30 * time.Second
)

func (v *Verifier) Verify(ctx context.Context, token string) (Claims, error) {
	parsed, err := jwt.Parse(token, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"ES256", "RS256"}), jwt.WithAudience(v.Audience), jwt.WithExpirationRequired())
	if err != nil {
		return Claims{}, err
	}
	sub, _ := parsed.Claims.GetSubject()
	parts := strings.Split(sub, "/")
	if len(parts) != 3 || parts[0] != "actor" || parts[1] == "" || parts[2] == "" {
		return Claims{}, fmt.Errorf("subject %q is not an actor", sub)
	}
	return Claims{Sub: sub, Atespace: parts[1], Actor: parts[2]}, nil
}

func (v *Verifier) key(ctx context.Context, kid string) (any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k, ok := v.keys[kid]
	stale := time.Since(v.fetched) > jwksTTL
	if ok && !stale {
		return k, nil
	}
	if stale || time.Since(v.fetched) > jwksMinRefetch {
		keys, err := v.fetch(ctx)
		if err != nil {
			if ok {
				return k, nil // keep serving the cached key if the issuer is briefly unreachable
			}
			return nil, err
		}
		v.keys, v.fetched = keys, time.Now()
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("unknown key id %q", kid)
}

func (v *Verifier) fetch(ctx context.Context) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.JWKSURL, nil)
	if err != nil {
		return nil, err
	}
	c := v.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks: status %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct{ Kty, Crv, Kid, X, Y, N, E string } `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, k := range set.Keys {
		switch k.Kty {
		case "EC":
			if k.Crv != "P-256" {
				continue
			}
			x, err1 := b64int(k.X)
			y, err2 := b64int(k.Y)
			if err1 != nil || err2 != nil {
				continue
			}
			out[k.Kid] = &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
		case "RSA":
			n, err1 := b64int(k.N)
			e, err2 := b64int(k.E)
			if err1 != nil || err2 != nil {
				continue
			}
			out[k.Kid] = &rsa.PublicKey{N: n, E: int(e.Int64())}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("jwks: no usable keys")
	}
	return out, nil
}

func b64int(s string) (*big.Int, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(b), nil
}
