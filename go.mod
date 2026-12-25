module github.com/chr0nzz/traefik-manager

go 1.27.5

require (
	github.com/oschwald/maxminddb-golang/v2 v2.10.1
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/crypto v0.62.0
	golang.org/x/net v0.65.0
	golang.org/x/sys v0.51.0
	golang.org/x/text v0.45.0
)

replace go.yaml.in/yaml/v3 => ./third_party/goyaml
