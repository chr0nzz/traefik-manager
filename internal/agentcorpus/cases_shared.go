package agentcorpus

const madeUpCertificate = "LS0tLS1CRUdJTiBDRVJUSUZJQ0FURS0tLS0tCk1JSUJhakNDQVJDZ0F3SUJBZ0lVSHVkcWxaZE9vR0k5Z2dlUCtMYkg2OEQzZlg0d0NnWUlLb1pJemowRUF3SXcKR3pFWk1CY0dBMVVFQXd3UVlYQndMbVY0WVcxd2JHVXVkR1Z6ZERBZUZ3MHlOVEF4TURFd01EQXdNREJhRncwegpOVEF4TURFd01EQXdNREJhTUJzeEdUQVhCZ05WQkFNTUVHRndjQzVsZUdGdGNHeGxMblJsYzNRd1dUQVRCZ2NxCmhrak9QUUlCQmdncWhrak9QUU1CQndOQ0FBVFY3Q0Q2UGt6YnhYN01scXI2NnhFUktDK2NIN1ptOS9kY3VQcFMKLzVIWDRTNlI0RTJialBFL2FEc1hpcFQ4UzVZbUExU2xxQ2VkRkZCbFVRWHJjdS9Pb3pJd01EQWRCZ05WSFE0RQpGZ1FVRjh6dDg5NzdJcTBsTXRjV2JPeTVRSkticTFRd0R3WURWUjBUQVFIL0JBVXdBd0VCL3pBS0JnZ3Foa2pPClBRUURBZ05JQURCRkFpRUExYzNXeTROYmhHM2xOUjhQSDB6dlM2b1JhbzFtZEhTb2o2UWJ6aGI2VmxvQ0lEN2cKMVFhdDlNV3pjMVBXOXlBbFpSem8wU3lyb2J2TUQ5TUpVU2c2UExTUQotLS0tLUVORCBDRVJUSUZJQ0FURS0tLS0tCg=="

const webConfig = "# routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n"

const otherConfig = "http:\n  routers:\n    other:\n      rule: Host(`other.example.test`)\n      service: other\n  services:\n    other:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.6:80\n"

const staticConfig = "entryPoints:\n  web:\n    address: \":80\"\nexperimental:\n  plugins:\n    demo:\n      moduleName: github.com/example/demo\n      version: v1.2.3\n    second:\n      moduleName: github.com/example/second\n      version: v0.1.0\n      settings:\n        useUnsafe: true\n"

func store(names ...string) string {
	out := ""
	for i, name := range names {
		if i > 0 {
			out += ","
		}
		out += `{"domain":{"main":"` + name + `","sans":["www.` + name + `"]},"certificate":"` + madeUpCertificate + `","key":"bWFkZSB1cA==","Store":"default"}`
	}
	return `{"letsencrypt":{"Account":{"Email":"someone@example.test","PrivateKey":"bWFkZSB1cA=="},"Certificates":[` + out + `]}}`
}

type Route struct{ Method, Path string }

var Routes = []Route{
	{"GET", "/health"},
	{"GET", "/api/events"},
	{"GET", "/api/keys"}, {"POST", "/api/keys"}, {"DELETE", "/api/keys/{}"},
	{"GET", "/api/configs"}, {"POST", "/api/configs"},
	{"GET", "/api/static"}, {"POST", "/api/static"}, {"GET", "/api/traefik/plugins"},
	{"GET", "/api/backups"}, {"POST", "/api/backup/create"}, {"POST", "/api/restore/{}"}, {"POST", "/api/backup/delete/{}"},
	{"GET", "/api/routes/{}/raw"}, {"POST", "/api/routes/{}/raw"},
	{"GET", "/api/traefik/overview"}, {"GET", "/api/traefik/version"}, {"GET", "/api/traefik/entrypoints"}, {"GET", "/api/traefik/router/{}"},
	{"GET", "/api/traefik/routers"}, {"GET", "/api/traefik/services"}, {"GET", "/api/traefik/middlewares"}, {"GET", "/api/traefik/logs"},
	{"GET", "/api/static/status"}, {"POST", "/api/static/restart"},
	{"GET", "/api/traefik/certs"}, {"GET", "/api/traefik/certs/status"}, {"POST", "/api/traefik/certs/delete"},
	{"GET", "/api/crowdsec/decisions"}, {"POST", "/api/crowdsec/decisions"}, {"DELETE", "/api/crowdsec/decisions/{}"}, {"GET", "/api/crowdsec/decisions/search"},
	{"GET", "/api/crowdsec/alerts"}, {"GET", "/api/crowdsec/summary"},
	{"GET", "/api/backup/git/status"}, {"POST", "/api/backup/git/push"}, {"POST", "/api/backup/git/test"}, {"GET", "/api/backup/git/commits"},
	{"GET", "/api/backup/git/commit/{}/diff"}, {"POST", "/api/backup/git/restore/{}"}, {"DELETE", "/api/backup/git/repo"},
}
