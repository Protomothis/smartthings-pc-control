package webui

// The WebUI side of optional add-ons (#186): the Linux client's Proxmox
// extension shows a guest card on the control tab and its own card on the
// settings tab. The page knows nothing of Proxmox: an add-on describes its
// cards declaratively (ExtView), the page draws them with textContent only,
// and their buttons, switches and forms come back through the routes below,
// behind the same session, method and CSRF checks as every other /api
// route.
//
//	GET  /api/ext?lang=ko          {"extensions":[ExtView…]}
//	GET  /api/ext/{id}?lang=ko     one ExtView (404 when it has nothing to show)
//	POST /api/ext/{id}/action      {"item":"101","action":"start"} or {"action":"control","value":true}
//	POST /api/ext/{id}/setup       {"form":"token","values":{…}}

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/httpx"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
)

// extTimeout bounds one add-on action or setup (a token check is a few
// local API calls).
const extTimeout = 20 * time.Second

// Extension is an add-on's part of the page.
type Extension interface {
	// ID names it in the routes: [a-z0-9-]+.
	ID() string
	// View is its cards in lang ("ko" or "en"); ok false when it has
	// nothing to show on this machine (Proxmox VE absent). It answers from
	// memory: the page asks every few seconds. It never carries a secret.
	View(lang string) (v ExtView, ok bool)
	// Action runs a button or a switch and says what happened (a toast).
	// A refusal is an *ExtError.
	Action(ctx context.Context, lang string, a ExtAction) (string, error)
	// Setup takes one of its forms.
	Setup(ctx context.Context, lang string, form string, values map[string]string) (string, error)
}

// ExtError is an add-on's refusal: the HTTP status, a code the page may
// know and a message in the page's language.
type ExtError struct {
	Status  int
	Code    string
	Message string
}

func (e *ExtError) Error() string { return e.Code + ": " + e.Message }

// ExtView is an add-on's cards.
type ExtView struct {
	ID    string    `json:"id"`
	Cards []ExtCard `json:"cards"`
}

// ExtCard is one card: a title with a badge, then in this order a notice,
// label/value lines, items with buttons, switches, copyable commands, a
// form and card buttons. Everything is plain text.
type ExtCard struct {
	ID string `json:"id"`
	// Tab is the page tab it goes on: "control" or "settings".
	Tab      string      `json:"tab"`
	Title    string      `json:"title"`
	Badge    *ExtBadge   `json:"badge,omitempty"`
	Notice   *ExtNotice  `json:"notice,omitempty"`
	Lines    []ExtLine   `json:"lines,omitempty"`
	Items    []ExtItem   `json:"items,omitempty"`
	Toggles  []ExtToggle `json:"toggles,omitempty"`
	Commands []ExtCopy   `json:"commands,omitempty"`
	Form     *ExtForm    `json:"form,omitempty"`
	Buttons  []ExtButton `json:"buttons,omitempty"`
	Hint     string      `json:"hint,omitempty"`
}

// ExtBadge is the title's badge; Tone is "", ok, warn or bad.
type ExtBadge struct {
	Text string `json:"text"`
	Tone string `json:"tone,omitempty"`
}

// ExtNotice is a boxed message; Tone is "", ok, warn or bad.
type ExtNotice struct {
	Text string `json:"text"`
	Tone string `json:"tone,omitempty"`
}

// ExtLine is a label and its value.
type ExtLine struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// ExtItem is one row of a list (a guest): its name, a smaller kind, a
// status badge and its buttons.
type ExtItem struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Kind    string      `json:"kind,omitempty"`
	Status  string      `json:"status,omitempty"`
	Tone    string      `json:"tone,omitempty"`
	Actions []ExtButton `json:"actions,omitempty"`
}

// ExtButton posts {"item":…,"action":ID}. Confirm, when set, is asked
// first; Tone "danger" draws it red.
type ExtButton struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Confirm string `json:"confirm,omitempty"`
	Tone    string `json:"tone,omitempty"`
}

// ExtToggle is a switch: changing it posts {"action":ID,"value":on}.
type ExtToggle struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Sub      string `json:"sub,omitempty"`
	On       bool   `json:"on"`
	Disabled bool   `json:"disabled,omitempty"`
}

// ExtCopy is a command line with a copy button.
type ExtCopy struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

// ExtForm posts its fields to the setup route as {"form":ID,"values":{…}}.
type ExtForm struct {
	ID     string     `json:"id"`
	Title  string     `json:"title,omitempty"`
	Fields []ExtField `json:"fields"`
	Submit string     `json:"submit"`
}

// ExtField is one input; Type is "text" or "password".
type ExtField struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Type        string `json:"type"`
	Placeholder string `json:"placeholder,omitempty"`
}

// ExtAction is a button press or a switch change.
type ExtAction struct {
	Item   string `json:"item,omitempty"`
	Action string `json:"action"`
	Value  *bool  `json:"value,omitempty"`
}

// extLang is the page's language for the add-on texts.
func extLang(r *http.Request) string {
	if r.URL.Query().Get("lang") == "en" {
		return "en"
	}
	return "ko"
}

// extension is the add-on id, nil when there is none.
func (s *Server) extension(id string) Extension {
	for _, x := range s.d.Extensions {
		if x.ID() == id {
			return x
		}
	}
	return nil
}

// serveExtList serves GET /api/ext: every add-on that has something to show.
func (s *Server) serveExtList(w http.ResponseWriter, r *http.Request) {
	lang := extLang(r)
	out := []ExtView{}
	for _, x := range s.d.Extensions {
		if v, ok := x.View(lang); ok {
			v.ID = x.ID()
			out = append(out, v)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"extensions": out})
}

// serveExtView serves GET /api/ext/{id}.
func (s *Server) serveExtView(w http.ResponseWriter, r *http.Request) {
	x := s.extension(r.PathValue("id"))
	if x == nil {
		writeAPIError(w, http.StatusNotFound, "No such extension")
		return
	}
	v, ok := x.View(extLang(r))
	if !ok {
		writeAPIError(w, http.StatusNotFound, "Nothing to show")
		return
	}
	v.ID = x.ID()
	httpx.WriteJSON(w, http.StatusOK, v)
}

// serveExtAction serves POST /api/ext/{id}/action.
func (s *Server) serveExtAction(w http.ResponseWriter, r *http.Request) {
	x := s.extension(r.PathValue("id"))
	if x == nil {
		writeAPIError(w, http.StatusNotFound, "No such extension")
		return
	}
	var a ExtAction
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(&a); err != nil || a.Action == "" {
		writeAPIError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), extTimeout)
	defer cancel()
	msg, err := x.Action(ctx, extLang(r), a)
	s.extReply(w, x.ID(), "action "+a.Action, msg, err)
}

// serveExtSetup serves POST /api/ext/{id}/setup.
func (s *Server) serveExtSetup(w http.ResponseWriter, r *http.Request) {
	x := s.extension(r.PathValue("id"))
	if x == nil {
		writeAPIError(w, http.StatusNotFound, "No such extension")
		return
	}
	var body struct {
		Form   string            `json:"form"`
		Values map[string]string `json:"values"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(&body); err != nil || body.Form == "" {
		writeAPIError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), extTimeout)
	defer cancel()
	msg, err := x.Setup(ctx, extLang(r), body.Form, body.Values)
	// The values may hold a secret: only the form's name is logged.
	s.extReply(w, x.ID(), "setup "+body.Form, msg, err)
}

// extReply answers an action or a setup: 200 {"status":"ok","message"}, or
// the add-on's refusal with its status and code.
func (s *Server) extReply(w http.ResponseWriter, id, what, msg string, err error) {
	if err == nil {
		logx.Printf("WebUI: extension %s %s", id, httpx.Truncate(what, 64))
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "message": msg})
		return
	}
	var xe *ExtError
	if !errors.As(err, &xe) {
		xe = &ExtError{Status: http.StatusInternalServerError, Code: "failed", Message: err.Error()}
	}
	status := xe.Status
	if status == 0 {
		status = http.StatusBadRequest
	}
	logx.Printf("WebUI: extension %s %s refused: %s", id, httpx.Truncate(what, 64), xe.Code)
	httpx.WriteJSON(w, status, map[string]string{"status": "error", "error": xe.Code, "message": xe.Message})
}
