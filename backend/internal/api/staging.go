package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Staging authenticates console sessions with provisioned and administrator-issued credentials.
func Staging(db *pgxpool.Pool, m *http.ServeMux, tokens map[int64]string) http.Handler {
	return withProvider(db, m, tokens, nil, "")
}

func Console(db *pgxpool.Pool, m *http.ServeMux, tokens map[int64]string) (http.Handler, error) {
	host, err := consoleOrigin()
	if err != nil {
		return nil, err
	}
	provider, err := identityFrom("/run/devops-oidc", host)
	if err != nil {
		return nil, err
	}
	return withProvider(db, m, tokens, provider, host), nil
}

func withProvider(db *pgxpool.Pool, m *http.ServeMux, tokens map[int64]string, provider *identityProvider, host origin) http.Handler {
	provider.register(m)
	accounts := make(map[[sha256.Size]byte]int64, len(tokens))
	for id, token := range tokens {
		key, ok := credential(token)
		if !ok || id <= 0 {
			continue
		}
		if _, exists := accounts[key]; exists {
			// Ambiguous credentials must never pick an account by map iteration order.
			accounts[key] = 0
			continue
		}
		accounts[key] = id
	}
	m.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		env := r.Context().Value(envKey{}).(requestEnv)
		var in struct {
			Token string `json:"token"`
		}
		if err := Decode(r, &in); err != nil {
			reply(w, env, nil, 0, err)
			return
		}
		key, ok := credential(in.Token)
		id, provisioned := accounts[key]
		if !ok || (provisioned && id == 0) {
			reply(w, env, nil, 0, Fail(401, "invalid_token", "登录令牌无效"))
			return
		}
		if provisioned {
			session(w, r, id)
			return
		}
		startSession(w, r, 0, key[:])
	})
	return serve(db, m, host)
}

func credential(token string) ([sha256.Size]byte, bool) {
	if len(token) != 64 {
		return [sha256.Size]byte{}, false
	}
	if _, err := hex.DecodeString(token); err != nil {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte(token)), true
}
