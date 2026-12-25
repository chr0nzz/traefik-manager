package agentrole

const (
	keptOrder  = "the store keeps the order and the null values Traefik wrote, like on the host"
	noRedirect = "redirects of the Docker API are not followed, like on the host"
	inspected  = "docker GET /containers/tm-corpus-no-such-container/json | User-Agent: traefik-manager-agent/<version>"
	certReset  = "restart: Traefik restart after a certificate change failed: cannot reach the Docker API: connection refused"
)

func init() {
	add := func(why string, now map[string]string, cases ...string) {
		differences = append(differences, difference{cases: cases, why: why, now: now})
	}
	docker := func(text string) string { return proxyFailure("docker_restart_failed", "docker restart failed", text) }
	add(shortTexts, map[string]string{"2.body": docker("cannot reach the Docker API: connection refused")}, "restart/DOCKER_HOST that is down")
	add(shortTexts, map[string]string{"2.body": docker("DOCKER_HOST is not a valid address")}, "restart/DOCKER_HOST that is no address")
	add(shortTexts, map[string]string{"2.body": docker("cannot reach the Docker API: TLS handshake failed (x509: certificate signed by unknown authority)")}, "restart/DOCKER_HOST with https")
	add(shortTexts, map[string]string{"1.body": docker("cannot reach the Docker API: connection closed without a response")}, "restart/Docker drops the connection")
	add(shortTexts, map[string]string{"2.body": docker("cannot reach the Docker API: dial unix /var/run/docker.sock: connect: no such file or directory")}, "restart/socket that is missing")
	add(shortTexts, map[string]string{"1.body": docker("cannot reach the Docker API: connection refused")}, "restart/socket that nobody serves")
	add(shortTexts, map[string]string{"events": certReset}, "certs/delete when Docker is down", "backups/restore a store when Docker is down")
	add(noRedirect, map[string]string{"1.body": docker("the Docker API returned 301 Moved Permanently, check DOCKER_HOST and TRAEFIK_CONTAINER"), "1.sent": inspected}, "restart/Docker redirects")
	add(keptOrder, map[string]string{"file acme/acme.json": `0600 {
  "b": {
    "Certificates": [
      {
        "domain": {
          "main": "b.example.test"
        }
      }
    ]
  },
  "a": {
    "Certificates": [
      {
        "domain": {
          "main": "a.example.test"
        }
      }
    ]
  },
  "letsencrypt": {
    "Account": {
      "Registration": {
        "body": {
          "n": 12345678901234567890
        }
      }
    },
    "Certificates": []
  }
}`}, "certs/several resolvers")
	add(keptOrder, map[string]string{"file acme/acme.json": `0600 {
  "letsencrypt": {
    "Certificates": [
      5,
      null,
      {},
      {
        "domain": "x"
      },
      {
        "domain": {
          "main": 7,
          "sans": "y"
        }
      }
    ]
  },
  "none": null,
  "text": "x",
  "empty": {
    "Certificates": null
  },
  "list": []
}`}, "certs/odd entries")
}
