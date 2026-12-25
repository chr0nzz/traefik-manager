package staticedit

import (
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

func (e *editor) api(p payload) {
	if !p.on("enabled", true) {
		e.pop(e.root, "api")
		return
	}
	api := dictOrNew(e.root, "api")
	if !p.on("dashboard", true) {
		e.set(api, "dashboard", false)
	} else if has(api, "dashboard") {
		e.set(api, "dashboard", true)
	}
	if p.on("insecure", false) {
		e.set(api, "insecure", true)
	} else if has(api, "insecure") {
		e.set(api, "insecure", false)
	}
	e.setOrPop(api, "debug", p.on("debug", false), true)
	e.set(e.root, "api", api)
}

func (e *editor) logs(p payload) {
	log := dictOrNew(e.root, "log")
	level := settings.PyStr(p.get("level", "ERROR"))
	level = strings.ToUpper(level)
	e.setOrPop(log, "level", level != "" && level != "ERROR", level)
	e.setOrPop(log, "format", p.text("log_format") == "json", "json")
	file := p.text("log_file")
	e.setOrPop(log, "filePath", file != "", file)
	for _, k := range [][2]string{{"maxSize", "log_max_size"}, {"maxBackups", "log_max_backups"}, {"maxAge", "log_max_age"}} {
		v := p.text(k[1])
		if v == "" || file == "" {
			e.pop(log, k[0])
			continue
		}
		if !digits(v) {
			refuse(400, "Rotation %(yaml_key)s must be a whole number, got %(value)s", param("yaml_key", k[0]), param("value", settings.PyRepr(v)))
		}
		e.set(log, k[0], whole(v))
	}
	e.setOrPop(log, "compress", p.on("log_compress", false) && file != "", true)
	e.attach(e.root, "log", log)
	if p.on("accessLog", false) {
		e.accessLog(p)
	} else {
		e.pop(e.root, "accessLog")
	}
}

func (e *editor) accessLog(p payload) {
	al := dictOrNew(e.root, "accessLog")
	path := p.text("accessLogPath")
	e.setOrPop(al, "filePath", path != "", path)
	e.setOrPop(al, "format", p.text("al_format") == "json", "json")
	if buf := p.text("al_buffering"); buf != "" {
		if !digits(buf) {
			refuse(400, "Buffering must be a whole number of lines, got %(buffer)s", param("buffer", settings.PyRepr(buf)))
		}
		e.set(al, "bufferingSize", whole(buf))
	} else {
		e.pop(al, "bufferingSize")
	}
	filters := dictOrNew(al, "filters")
	codes, bad := p.words("al_status_codes"), []string{}
	for _, c := range codes {
		if !codeForm.MatchString(c) {
			bad = append(bad, c)
		}
	}
	if len(bad) > 0 {
		refuse(400, "Invalid status code filter: %(bad_codes)s", param("bad_codes", strings.Join(bad, ", ")))
	}
	e.setOrPop(filters, "statusCodes", len(codes) > 0, strs(codes))
	e.setOrPop(filters, "retryAttempts", p.on("al_retry", false), true)
	shortest := p.text("al_min_duration")
	if shortest != "" && !duration(shortest) {
		refuse(400, "Invalid min duration: %(min_dur)s - use forms like 200ms, 1s", param("min_dur", settings.PyRepr(shortest)))
	}
	e.setOrPop(filters, "minDuration", shortest != "", durationValue(shortest))
	e.attach(al, "filters", filters)
	mode := p.text("al_headers_mode")
	fields := dictOrNew(al, "fields")
	headers := dictOrNew(fields, "headers")
	e.setOrPop(headers, "defaultMode", mode == "keep" || mode == "redact", mode)
	e.attach(fields, "headers", headers)
	e.attach(al, "fields", fields)
	e.set(e.root, "accessLog", al)
}

func (e *editor) providers(p payload) {
	list := e.block("providers")
	if p.on("docker", false) {
		docker := dictOrNew(list, "docker")
		endpoint := p.text("dockerEndpoint")
		e.setOrPop(docker, "endpoint", endpoint != "" && endpoint != "unix:///var/run/docker.sock", endpoint)
		e.setOrPop(docker, "exposedByDefault", !p.on("dockerExposedByDefault", true), false)
		e.setOrPop(docker, "watch", !p.on("dockerWatch", true), false)
		e.set(list, "docker", docker)
	} else {
		e.pop(list, "docker")
	}
	if p.on("file", false) {
		file := dictOrNew(list, "file")
		dir := p.text("fileDirectory")
		e.setOrPop(file, "directory", dir != "", dir)
		e.setOrPop(file, "watch", !p.on("fileWatch", true), false)
		e.set(list, "file", file)
	} else {
		e.pop(list, "file")
	}
	throttle := p.text("providers_throttle")
	if throttle != "" && !duration(throttle) {
		refuse(400, "Invalid providers throttle: %(throttle)s - use forms like 2s, 500ms", param("throttle", settings.PyRepr(throttle)))
	}
	e.setOrPop(list, "providersThrottleDuration", throttle != "", durationValue(throttle))
	if len(list.Content) == 0 {
		e.pop(e.root, "providers")
	}
}

func (e *editor) provider(ed Edit, p payload) {
	list := e.block("providers")
	if ed.Action == actionRemove {
		e.pop(list, ed.Name)
	} else {
		e.taken(ed, "A provider named %(name)s already exists", list)
		if ed.renames() && ed.OldName != "" {
			e.pop(list, ed.OldName)
		}
		e.set(list, ed.Name, providerSettings(e.budget, p.text("yaml_config")))
	}
	if len(list.Content) == 0 {
		e.pop(e.root, "providers")
	}
}

func providerSettings(budget *routes.Budget, src string) any {
	if src == "" {
		return yamlrt.Map{}
	}
	invalid := func(why string) { refuse(400, "Invalid YAML: %(error)s", param("error", why)) }
	if odd := settings.UnusualText(src); odd != "" {
		invalid(odd + " is not supported here")
	}
	if _, ok := routes.ChargeYAML(budget, src); !ok {
		stop()
	}
	if _, err := yamlrt.ParseStatic([]byte(src)); err != nil {
		invalid(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	root, err := parse(budget, src)
	if err != nil {
		invalid("only one document of plain settings is supported here")
	}
	if root == nil || isNull(root) {
		return yamlrt.Map{}
	}
	if root.Kind != yaml.MappingNode {
		refuse(400, "Provider settings must be a YAML mapping")
	}
	r := &reader{left: maxValues, plain: true}
	return r.value(root, 0)
}

func (e *editor) observability(p payload) {
	if !p.on("ping", false) {
		e.pop(e.root, "ping")
	} else if dict(e.root, "ping") == nil {
		e.set(e.root, "ping", yamlrt.Map{})
	}
	metrics := dictOrNew(e.root, "metrics")
	if p.on("prometheus", false) {
		prom := dictOrNew(metrics, "prometheus")
		e.setOrPop(prom, "addEntryPointsLabels", !p.on("prom_ep_labels", true), false)
		e.setOrPop(prom, "addRoutersLabels", p.on("prom_router_labels", false), true)
		e.setOrPop(prom, "addServicesLabels", !p.on("prom_svc_labels", true), false)
		e.set(metrics, "prometheus", prom)
	} else {
		e.pop(metrics, "prometheus")
	}
	e.attach(e.root, "metrics", metrics)
	if p.on("tracing", false) {
		e.tracing(p)
	} else {
		e.pop(e.root, "tracing")
	}
}

func sampleRate(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if !rateForm.MatchString(s) || err != nil || !(f >= 0 && f <= 1) {
		refuse(400, "Sample rate must be a number between 0 and 1, got %(route)s", param("route", settings.PyRepr(s)))
	}
	return f
}

func (e *editor) tracing(p payload) {
	tracing := dictOrNew(e.root, "tracing")
	service := p.text("trace_service")
	e.setOrPop(tracing, "serviceName", service != "", service)
	if rate := p.text("trace_sample"); rate != "" {
		e.set(tracing, "sampleRate", sampleRate(rate))
	} else {
		e.pop(tracing, "sampleRate")
	}
	otlp := dictOrNew(tracing, "otlp")
	if endpoint := p.text("trace_endpoint"); endpoint != "" {
		http := dictOrNew(otlp, "http")
		e.set(http, "endpoint", endpoint)
		e.set(otlp, "http", http)
	} else if http := dict(otlp, "http"); http != nil {
		e.pop(http, "endpoint")
		e.attach(otlp, "http", http)
	}
	e.attach(tracing, "otlp", otlp)
	e.set(e.root, "tracing", tracing)
}
