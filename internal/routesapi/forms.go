package routesapi

import (
	"encoding/json"
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

var plainFormTexts = map[string]string{
	"save_entry":        "Error saving configuration",
	"delete_entry":      "Error deleting",
	"save_middleware":   "Error saving middleware",
	"delete_middleware": "Error deleting middleware",
}

type plainForm struct {
	gate.Handler
	failed string
}

type refusedForm string

func isFetch(c *gate.Call) bool { return c.Request().Header.Get("X-Requested-With") == "fetch" }

func (f plainForm) Decide(c *gate.Call) bool {
	if f.Handler.(gate.Decider).Decide(c) {
		return true
	}
	if text := c.RefusalText(); text != "" && !isFetch(c) {
		c.State = refusedForm(text)
		return true
	}
	return false
}

func (f plainForm) Serve(c *gate.Call) gate.Reply {
	if text, refused := c.State.(refusedForm); refused {
		c.Flash("error", string(text))
		return gate.Redirect(c.ScriptRoot() + "/")
	}
	reply := f.Handler.Serve(c)
	if isFetch(c) {
		return reply
	}
	var answer struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	if json.Unmarshal(reply.Body, &answer) != nil || answer.Message == "" {
		answer.OK, answer.Message = false, c.T().Gettext(f.failed)
	}
	category := "error"
	if answer.OK && reply.Status == http.StatusOK {
		category = "success"
	}
	c.Flash(category, answer.Message)
	return gate.Redirect(c.ScriptRoot() + "/")
}
