package pqlog

import (
	"bytes"
	"net/netip"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

const unknownDevice = "unknown"

type device struct {
	code, name string
	marks      []string
}

var devices = []device{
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
	{"monitoring", "Monitoring", []string{"uptime-kuma", "prometheus", "blackbox", "zabbix", "gatus", "statping", "healthchecks"}},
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

var scanners = []string{"censys", "shodan", "zgrab", "masscan", "nuclei", "nikto", "sqlmap", "leakix", "internet-measurement", "internetmeasurement", "internettl", "netcraft", "projectdiscovery", "gobuster", "dirbuster", "wpscan", "+http"}

var scannerWords = map[string]bool{"bot": true, "bots": true, "spider": true, "crawl": true, "crawler": true, "crawling": true, "scan": true, "scans": true, "scanner": true, "scanning": true, "probe": true, "probes": true, "nmap": true, "expanse": true}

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

func isScanner(raw []byte) bool {
	agent := bytes.ToLower(raw[:min(len(raw), 512)])
	for _, s := range scanners {
		if bytes.Contains(agent, []byte(s)) {
			return true
		}
	}
	for start, i := 0, 0; i <= len(agent); i++ {
		if i < len(agent) && (agent[i] >= 'a' && agent[i] <= 'z' || agent[i] >= '0' && agent[i] <= '9') {
			continue
		}
		word := string(agent[start:i])
		start = i + 1
		named := i < len(agent) && (agent[i] == '/' || agent[i] == '-')
		if scannerWords[word] || strings.HasSuffix(word, "spider") || strings.HasSuffix(word, "crawler") || named && strings.HasSuffix(word, "bot") {
			return true
		}
	}
	return false
}

var shared = netip.MustParsePrefix("100.64.0.0/10")

func atHome(raw []byte) bool {
	a, err := netip.ParseAddr(string(raw[:min(len(raw), 64)]))
	if err != nil {
		return false
	}
	a = a.Unmap().WithZone("")
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || shared.Contains(a)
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
	case "monitoring":
		name = t.Gettext("Monitoring")
	}
	if name == "" {
		name = t.Gettext("Unknown device")
	}
	if on == "" {
		return name
	}
	return i18n.Render(&i18n.Spec{ID: "%(device)s on %(system)s", Params: []i18n.Param{{Key: "device", Value: name}, {Key: "system", Value: on}}}, t)
}
