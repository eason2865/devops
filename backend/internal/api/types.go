package api

import (
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"io"
	"net/http"
)

type Actor struct {
	ID    int64
	Admin bool
}
type Handler func(*http.Request, pgx.Tx, Actor) (any, error)
type problem struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p *problem) Error() string              { return p.Code }
func Fail(status int, code, msg string) error { return &problem{status, code, msg} }
func Decode(r *http.Request, dst any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || !errors.Is(d.Decode(new(any)), io.EOF) {
		return Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	return nil
}
func Page(items any, next string) any { return map[string]any{"items": items, "next_cursor": next} }
