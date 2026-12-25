package agentcorpus

import "time"

const container = "tm-corpus-no-such-container"

func docker(code int) *Service {
	return &Service{Script: Script{
		"GET /containers/json": status(403, "no"), "GET /containers/" + container + "/json": body(`{"Id":"made-up"}`), "GET /version": body(`{"ApiVersion":"1.51"}`),
		"POST /containers/" + container + "/restart": status(code, ""),
	}}
}

func (s *Service) with(more Script) *Service {
	c := *s
	c.Script = s.Script.with(more)
	return &c
}

func (s *Service) on(socket string) *Service {
	c := *s
	c.Socket = socket
	return &c
}

func restartCases() []Case {
	proxy := Env{"RESTART_METHOD": "proxy", "DOCKER_HOST": "tcp://{docker address}", "TRAEFIK_CONTAINER": container}
	pill := Env{"RESTART_METHOD": "poison-pill", "SIGNAL_FILE_PATH": "{D}/signal/restart.sig"}
	now, state := post("/api/static/restart", ""), get("/api/static/status")
	up := &Service{Script: Script{"GET /api/overview": body("{}")}}
	inspect := func(name string, r Reply) Case {
		return Case{Name: name, Env: proxy, Docker: docker(204).with(Script{"GET /containers/" + container + "/json": {r}}), Steps: []Step{now, state}}
	}
	asked := func(name string, code int) Case {
		return Case{Name: name, Env: proxy, Docker: docker(code), Steps: []Step{now, state}}
	}
	host := func(name, address string) Case {
		return Case{Name: name, Env: proxy.with("DOCKER_HOST", address), Docker: docker(204), Steps: []Step{now, state}}
	}
	times := func(n int) []Step {
		var out []Step
		for range n {
			out = append(out, now)
		}
		return out
	}
	return []Case{
		{Name: "nothing set", Steps: []Step{state, now}},
		{Name: "unknown method", Env: Env{"RESTART_METHOD": "magic"}, Traefik: up, Steps: []Step{state, now}},
		{Name: "status with a static config", Env: Env{"STATIC_CONFIG_PATH": "{D}/static/traefik.yml", "TRAEFIK_CONTAINER": "edge", "TRAEFIK_API_USER": "admin", "TRAEFIK_API_PASSWORD": "made-up"}, Files: Tree{"static/traefik.yml": text(staticConfig)}, Traefik: up, Steps: []Step{state}},
		{Name: "status when Traefik wants a sign-in", Traefik: &Service{Script: Script{"*": status(401, "")}}, Steps: []Step{state}},
		{Name: "status when Traefik redirects", Traefik: &Service{Script: Script{"*": {{Status: 302, Header: map[string]string{"Location": "/"}}}}}, Steps: []Step{state}},
		{Name: "status when Traefik does not answer", Traefik: &Service{Script: Script{"*": {{Hang: true}}}}, Steps: []Step{state}},
		{Name: "signal file", Env: pill, Files: Tree{"signal": folder(0o755)}, Steps: []Step{state, now, state}},
		{Name: "signal file that is there", Env: pill, Files: Tree{"signal/restart.sig": mode(0o600, "something longer than restart\n")}, Steps: []Step{now}},
		{Name: "signal file not set", Env: Env{"RESTART_METHOD": "poison-pill"}, Steps: []Step{state, now}},
		{Name: "signal file that cannot be written", Env: pill, Steps: []Step{now, state}},
		{Name: "method in capitals", Env: pill.with("RESTART_METHOD", " Poison-Pill "), Files: Tree{"signal": folder(0o755)}, Steps: []Step{state, now}},
		{Name: "socket", Env: Env{"RESTART_METHOD": "socket", "TRAEFIK_CONTAINER": container}, Docker: docker(204).on(fakeSocket), Steps: []Step{state, now, state}},
		{Name: "socket ignores DOCKER_HOST", Env: Env{"RESTART_METHOD": "socket", "TRAEFIK_CONTAINER": container, "DOCKER_HOST": "tcp://127.0.0.1:1"}, Docker: docker(204).on(fakeSocket), Steps: []Step{state, now}},
		{Name: "socket that is missing", Env: Env{"RESTART_METHOD": "socket", "TRAEFIK_CONTAINER": container}, Steps: []Step{state, now, state}},
		{Name: "socket that nobody serves", Env: Env{"RESTART_METHOD": "socket", "TRAEFIK_CONTAINER": container}, Files: Tree{fakeSocket: text("")}, Steps: []Step{now}},
		{Name: "proxy without DOCKER_HOST", Env: Env{"RESTART_METHOD": "proxy", "TRAEFIK_CONTAINER": container}, Docker: docker(204).on(fakeSocket), Steps: []Step{state, now}},
		{Name: "proxy", Env: proxy, Docker: docker(204), Traefik: up, Steps: []Step{state, now, state}},
		{Name: "proxy that allows too much", Env: proxy, Docker: docker(204).with(Script{"GET /containers/json": body("[]")}), Steps: []Step{state, now, state}},
		host("DOCKER_HOST with http", "http://{docker address}"),
		host("DOCKER_HOST without a scheme", "{docker address}"),
		host("DOCKER_HOST with a slash and spaces", "  tcp://{docker address}//  "),
		{Name: "DOCKER_HOST with https", Env: proxy.with("DOCKER_HOST", "https://{docker address}"), Docker: &Service{Script: docker(204).Script, TLS: true}, Steps: []Step{state, now}},
		{Name: "DOCKER_HOST with unix", Env: proxy.with("DOCKER_HOST", "unix://{D}/other.sock"), Docker: docker(204).on("other.sock"), Steps: []Step{state, now, state}},
		{Name: "DOCKER_HOST with only unix", Env: proxy.with("DOCKER_HOST", "unix://"), Docker: docker(204).on(fakeSocket), Steps: []Step{state, now}},
		{Name: "DOCKER_HOST that is down", Env: proxy.with("DOCKER_HOST", "tcp://127.0.0.1:1"), Steps: []Step{state, now, state}},
		{Name: "DOCKER_HOST that is no address", Env: proxy.with("DOCKER_HOST", "tcp://[bad"), Steps: []Step{state, now}},
		{Name: "Docker behind an HTTP proxy", Env: proxy.with("DOCKER_HOST", "tcp://docker.test:2375", "HTTP_PROXY", "{docker}"), Docker: &Service{Script: Script{
			"GET http://docker.test:2375/containers/json": status(403, "no"), "GET http://docker.test:2375/containers/" + container + "/json": body("{}"), "POST http://docker.test:2375/containers/" + container + "/restart": status(204, "")}}, Steps: []Step{now, state}},
		inspect("no such container", Reply{Status: 404, Body: `{"message":"No such container"}`}),
		inspect("inspect is not allowed", Reply{Status: 403, Body: "no"}),
		inspect("Docker wants a sign-in", Reply{Status: 401}),
		inspect("Docker has an error", Reply{Status: 500, Body: "x"}),
		inspect("Docker redirects", Reply{Status: 301, Header: map[string]string{"Location": "/elsewhere"}}),
		inspect("Docker drops the connection", Reply{Drop: true}),
		inspect("Docker is slow", Reply{Body: "{}", Wait: 1200 * time.Millisecond}),
		asked("the restart is not allowed", 403),
		asked("the container went away", 404),
		asked("the restart fails", 500),
		asked("the restart answers 200", 200),
		{Name: "an error goes away with the next restart", Env: proxy, Docker: docker(204).with(Script{"POST /containers/" + container + "/restart": {{Status: 500}, {Status: 204}}}), Steps: []Step{now, state, now, state}},
		{Name: "the limit", Env: pill, Files: Tree{"signal": folder(0o755)}, Steps: times(5)},
		{Name: "a lower limit", Env: pill.with("TMA_RESTART_LIMIT", "1"), Files: Tree{"signal": folder(0o755)}, Steps: times(2)},
		{Name: "the total limit", Env: pill.with("TMA_RESTART_LIMIT", "off", "TMA_RESTART_TOTAL_LIMIT", "2"), Files: Tree{"signal": folder(0o755)}, Steps: times(4)},
		{Name: "no limit", Env: pill.with("TMA_RESTART_LIMIT", "off", "TMA_RESTART_TOTAL_LIMIT", "none"), Files: Tree{"signal": folder(0o755)}, Steps: times(12)},
		{Name: "failed restarts do not count", Env: pill, Steps: times(6)},
	}
}
