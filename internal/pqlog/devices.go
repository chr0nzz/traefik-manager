package pqlog

import (
	"bytes"
	"net/netip"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

const (
	unknownDevice = "unknown"
	monitor       = "monitoring"
)

type device struct {
	code, name string
	marks      []string
}

var devices = []device{
	{monitor, "Uptime monitor", []string{"uptime", "pingdom", "statuscake", "site24x7", "updown.io", "hetrixtools", "checkly", "datadogsynthetics", "newrelicpinger", "freshping", "health-check-service", "cloudflare-healthchecks", "stackdrivermonitoring", "prometheus", "blackbox", "zabbix", "nagios", "check_http", "gatus", "statping", "healthchecks"}},
	{"docker", "Docker", []string{"docker/", "containerd/", "buildkit/", "podman/"}},
	{"chromecast", "Chromecast", []string{"crkey"}},
	{"roku", "Roku", []string{"roku"}},
	{"appletv", "Apple TV", []string{"appletv", "apple tv", "tvos"}},
	{"samsungtv", "Samsung TV", []string{"tizen", "smart-tv"}},
	{"lgtv", "LG TV", []string{"web0s", "webos"}},
	{"firetv", "Fire TV", []string{"aftb", "aftt", "aftm", "afts", "fire tv"}},
	{"androidtv", "Android TV", []string{"android tv", "bravia", "shield android", "googletv"}},
	{"playstation", "PlayStation", []string{"playstation"}},
	{"xbox", "Xbox", []string{"xbox"}},
	{"nintendo", "Nintendo", []string{"nintendo"}},
	{"immich", "Immich app", []string{"immich"}},
	{"nextcloud", "Nextcloud app", []string{"nextcloud", "mirall"}},
	{"homeassistant", "Home Assistant app", []string{"home assistant", "homeassistant"}},
	{"player", "Video player", []string{"jellyfin", "findroid", "plex", "emby", "kodi", "infuse", "vlc", "exoplayer", "media3", "stagefright", "libmpv", "lavf", "mpv", "applecoremedia"}},
	{"git", "Git", []string{"git/"}},
	{"edge", "Edge", []string{"edg/", "edga/", "edgios/"}},
	{"opera", "Opera", []string{"opr/"}},
	{"samsung", "Samsung Internet", []string{"samsungbrowser"}},
	{"firefox", "Firefox", []string{"firefox/", "fxios/"}},
	{"chrome", "Chrome", []string{"chrome/", "crios/", "chromium/"}},
	{"safari", "Safari", []string{"safari/"}},
	{"androidapp", "Android app", []string{"okhttp", "dalvik"}},
	{"appleapp", "Apple app", []string{"cfnetwork", "darwin/"}},
	{"script", "Script or program", []string{"curl/", "wget/", "python", "go-http-client", "java/", "node", "axios", "libwww", "powershell", "ruby", "perl", "rust", "reqwest", "aiohttp", "httpx"}},
}

var systems = []device{
	{"android", "Android", []string{"android"}},
	{"ios", "iPhone or iPad", []string{"iphone", "ipad", "ios"}},
	{"windows", "Windows", []string{"windows"}},
	{"mac", "Mac", []string{"mac os", "macintosh"}},
	{"linux", "Linux", []string{"linux"}},
}

var withSystem = map[string]bool{"immich": true, "nextcloud": true, "homeassistant": true, "edge": true, "opera": true, "firefox": true, "chrome": true, "safari": true, "player": true}

var scanners = []string{"censys", "shodan", "zgrab", "masscan", "nmap", "nuclei", "nikto", "sqlmap", "leakix", "l9explore", "l9tcpid", "internet-measurement", "internetmeasurement", "internettl", "netcraft", "projectdiscovery", "gobuster", "dirbuster", "wpscan", "expanse",
	"ahrefsbot", "semrushbot", "mj12bot", "dotbot", "blexbot", "dataforseobot", "serpstatbot", "megaindex", "zoominfobot", "bytespider", "gptbot", "claudebot", "ccbot", "amazonbot"}

var searchEngines = []string{"googlebot", "google-inspectiontool", "bingbot", "bingpreview", "duckduckbot", "yandexbot", "baiduspider", "applebot", "yahoo! slurp", "sogou", "seznambot", "qwantbot", "qwantify", "petalbot", "naverbot", "yeti/", "mojeekbot", "bravebot"}

func first(list []device, agent string) string {
	for _, d := range list {
		for _, m := range d.marks {
			if strings.Contains(agent, m) {
				return d.code
			}
		}
	}
	return ""
}

func deviceOf(raw []byte) string {
	agent := strings.ToLower(string(raw[:min(len(raw), 512)]))
	code := first(devices, agent)
	if code == "" {
		return unknownDevice
	}
	if withSystem[code] {
		if system := first(systems, agent); system != "" {
			return code + "/" + system
		}
	}
	return code
}

func named(list []string, raw []byte) bool {
	agent := bytes.ToLower(raw[:min(len(raw), 512)])
	return slices.ContainsFunc(list, func(name string) bool { return bytes.Contains(agent, []byte(name)) })
}

var shared = netip.MustParsePrefix("100.64.0.0/10")

func atHome(raw []byte) bool {
	home, _ := placeOf(raw)
	return home
}

func placeOf(raw []byte) (home, internet bool) {
	a, err := netip.ParseAddr(string(raw[:min(len(raw), 64)]))
	if err != nil {
		return false, false
	}
	a = a.Unmap().WithZone("")
	home = a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || shared.Contains(a)
	return home, !home
}

func nameOf(list []device, code string) string {
	for _, d := range list {
		if d.code == code {
			return d.name
		}
	}
	return ""
}

func DeviceName(code string, t *i18n.Translations) string {
	kind, system, _ := strings.Cut(code, "/")
	name, on := nameOf(devices, kind), nameOf(systems, system)
	switch kind {
	case "player":
		name = t.Gettext("Video player")
	case "script":
		name = t.Gettext("Script or program")
	case monitor:
		name = t.Gettext("Uptime monitor")
	}
	if name == "" {
		name = t.Gettext("Unknown device")
	}
	if on == "" {
		return name
	}
	return i18n.Render(&i18n.Spec{ID: "%(device)s on %(system)s", Params: []i18n.Param{{Key: "device", Value: name}, {Key: "system", Value: on}}}, t)
}
