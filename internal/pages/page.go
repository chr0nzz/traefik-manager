package pages

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

const (
	indexTemplate = "index.html"
	loginTemplate = "login.html"
)

type Page interface {
	template() string
	language() string
}

type Common struct {
	HTMLLang        string
	HTMLDir         string
	HTMLLangCode    string
	HTMLLangRegion  string
	I18NCatalog     json.RawMessage
	LanguageOptions []i18n.LanguageOption
	LanguageSetting string
	URLLanguage     string
	CSRFToken       string
	DefaultTheme    string
	Look            map[string]any
	AssetVersion    string
	BasePath        string

	scriptRoot string
	path       string
	query      string
}

func (c Common) language() string { return c.HTMLLang }

var addresses = func() map[string]string {
	out := map[string]string{}
	for _, p := range policy.Default().All() {
		if !strings.Contains(p.Rule, "<") {
			out[p.Endpoint] = p.Rule
		}
	}
	return out
}()

func URLFor(scriptRoot, endpoint string) (string, error) {
	path, ok := addresses[endpoint]
	if !ok {
		return "", fmt.Errorf("no address for %s", endpoint)
	}
	return scriptRoot + path, nil
}

func (c Common) URLFor(endpoint string, file ...string) (string, error) {
	if endpoint == "static" && len(file) == 1 {
		return c.scriptRoot + "/static/" + file[0], nil
	}
	if len(file) > 0 {
		return "", fmt.Errorf("%s takes no file", endpoint)
	}
	return URLFor(c.scriptRoot, endpoint)
}

func (c Common) LanguageHref(tag string) string {
	return i18n.LanguageHref(tag, c.BasePath, c.path, c.query)
}

type ConfigFile struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

type Middleware struct {
	ConfigFile string `json:"configFile"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	YAML       string `json:"yaml"`
}

type Index struct {
	Common
	Flashes         []gate.Flash
	Apps            []any
	Middlewares     []Middleware
	Domains         []string
	CertResolvers   []string
	ConfigFiles     []ConfigFile
	MultiConfig     bool
	ConfigDirSet    bool
	AuthEnabled     bool
	NoAuth          bool
	CrowdSecEnabled bool
	LogLineSteps    []int64
	UIPrefs         map[string]any
}

func (Index) template() string { return indexTemplate }

type signedOut struct {
	Common
	Error string
}

func (signedOut) template() string      { return loginTemplate }
func (signedOut) ForceChangeMode() bool { return false }
func (signedOut) OTPMode() bool         { return false }
func (signedOut) SetupMode() bool       { return false }
func (signedOut) ResetMode() bool       { return false }
