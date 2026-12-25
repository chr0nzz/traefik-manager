package agentrole

func init() {
	differences = append(differences, gitDifferences...)
}

const askpassForAll = `0700 #!/bin/sh
if [ -z "${GIT_ASKPASS_SCHEME+x}${GIT_ASKPASS_HOST+x}" ]; then
  case "$1" in
    *Username*) printf '%s' "$GIT_ASKPASS_USER" ;;
    *) printf '%s' "$GIT_ASKPASS_PASS" ;;
  esac
  exit
fi
p=$(printf '%s' "$1" | tr 'A-Z' 'a-z')
o="$GIT_ASKPASS_SCHEME://$GIT_ASKPASS_HOST"
case "$p" in
  "username for '$o': "|"username for '$o/"*) printf '%s' "$GIT_ASKPASS_USER" ;;
  "password for '$o': "|"password for '$o/"*|"password for '$GIT_ASKPASS_SCHEME://"*"@$GIT_ASKPASS_HOST': "|"password for '$GIT_ASKPASS_SCHEME://"*"@$GIT_ASKPASS_HOST/"*) printf '%s' "$GIT_ASKPASS_PASS" ;;
esac
`

var gitDifferences = []difference{
	{
		cases: []string{"git/an address that holds the token", "git/push with a sign-in", "git/push with a wrong token", "git/test with other credentials"},
		why:   "the script also works for agents 1.7 to 1.16",
		now:   map[string]string{"file backups/.git-askpass.sh": askpassForAll},
	},
	{
		cases: []string{"git/a raw save pushes"},
		why:   "the raw editor keeps comments and order",
		now: map[string]string{
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    # routes of the example\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n",
			"remote main":             "Traefik Manager Agent <traefik-manager-agent@localhost>: saved: route raw save\n100644 dynamic/dynamic.yml\n# routes of the example\nhttp:\n  routers:\n    # routes of the example\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80",
		},
	},
	{
		cases: []string{"git/forget a clone that cannot be removed"},
		why:   "a reset waits for the push lock first, so nothing is half removed",
		now: map[string]string{
			"1.body": "{\"code\":\"reset_failed\",\"error\":\"reset failed: open <D>/backups/.git-push.lock: permission denied\",\"ok\":false,\"params\":{\"detail\":\"open <D>/backups/.git-push.lock: permission denied\"}}",
			"clone":  "main at <commit 3>",
		},
	},
	{
		cases: []string{"git/push onto a history"},
		why:   "the first push to a repository with commits needs no identity in git",
		now: map[string]string{
			"1.body":   "{\"ok\":true}",
			"1.sent":   "git GET /repo.git/info/refs?service=git-receive-pack\ngit GET /repo.git/info/refs?service=git-upload-pack\ngit POST /repo.git/git-receive-pack\ngit POST /repo.git/git-upload-pack",
			"1.status": "200",
			"2.sent":   "git GET /repo.git/info/refs?service=git-upload-pack\ngit POST /repo.git/git-upload-pack",
		},
	},
	{
		cases: []string{"git/push over links in the repository"},
		why:   "links are never followed. Without a static config the agent leaves the static path of the repository alone",
		now: map[string]string{
			"remote main": "as before\n--\nTraefik Manager Agent <traefik-manager-agent@localhost>: saved: manual\n100644 dynamic/dynamic.yml\n# routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n120000 static\n/tmp",
		},
	},
	{
		cases: []string{"git/push without the stores and links"},
		why:   "links only lead to config files. A file that is not read is named",
		now: map[string]string{
			"events":      "storage: <D>/config/away.yml is not used: it is a link to a file that is not a config file",
			"1.body":      "{\"ok\":true,\"unreadable\":[{\"code\":\"file_unreadable\",\"error\":\"could not read away.yml: open <D>/config/away.yml: it is a link to a file that is not a config file\",\"name\":\"away.yml\",\"params\":{\"detail\":\"open <D>/config/away.yml: it is a link to a file that is not a config file\",\"file\":\"away.yml\"}}]}",
			"remote main": "Traefik Manager Agent <traefik-manager-agent@localhost>: saved: manual\n100644 dynamic/dynamic.yml\n# routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n100644 dynamic/link.yml\n# routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80",
		},
	},
	{
		cases: []string{"git/restore a file at the top"},
		why:   "a restore writes the bytes of the commit, the last line break stays",
		now: map[string]string{
			"file config/routes.yml": "0644 top: 1\n",
		},
	},
	{
		cases: []string{"git/restore a folder"},
		why:   "a restore does not bring back files that were deleted since, they are named",
		now: map[string]string{
			"1.body":                  "{\"ok\":true,\"restored\":2,\"skipped\":[\"more.yaml\",\"old.toml\"],\"warning\":\"Not restored, the agent does not have them or they are empty: more.yaml, old.toml\"}",
			"file config/dynamic.yml": "0644 a: 2\n",
			"file config/more.yaml":   absent,
			"file config/old.toml":    absent,
			"file static/traefik.yml": "0644 s: 2\n",
		},
	},
	{
		cases: []string{"git/restore a link"},
		why:   "a link in a commit is not a config file",
		now: map[string]string{
			"1.body":               "{\"code\":\"commit_no_configs\",\"error\":\"the commit holds no config files for this agent\",\"ok\":false}",
			"1.status":             "404",
			"file backups/backups": absent,
			"file backups/backups/dynamic.yml.<time 1>.bak": absent,
			"file config/dynamic.yml":                       absent,
		},
	},
	{
		cases: []string{"git/restore an empty file"},
		why:   "an empty file never empties the config",
		now: map[string]string{
			"1.body":               "{\"code\":\"commit_no_configs\",\"error\":\"the commit holds no config files for this agent\",\"ok\":false,\"params\":{\"skipped\":[\"dynamic.yml\"]}}",
			"1.status":             "404",
			"file backups/backups": absent,
			"file backups/backups/dynamic.yml.<time 1>.bak": absent,
			"file config/dynamic.yml":                       absent,
		},
	},
	{
		cases: []string{"git/restore into a read-only folder"},
		why:   "written like on the host (fileio.WriteThrough): a writable file in a read-only folder is written in place",
		now: map[string]string{
			"1.body":                  "{\"ok\":true,\"restored\":1}",
			"1.status":                "200",
			"events":                  "storage: Dynamic config at <D>/config is not writable (open <D>/config/.tma-write-probe.<pid>: permission denied)",
			"file config/dynamic.yml": "0644 a: 1\n",
		},
	},
	{
		cases: []string{"git/restore odd names"},
		why:   "a restore does not bring back files that were deleted since, they are named",
		now: map[string]string{
			"1.body":               "{\"code\":\"commit_no_configs\",\"error\":\"the commit holds no config files for this agent\",\"ok\":false,\"params\":{\"skipped\":[\"a.yml\",\"f.TOML\"]}}",
			"1.status":             "404",
			"file backups/backups": absent,
			"file backups/backups/dynamic.yml.<time 1>.bak": absent,
			"file config/a.yml":                             absent,
			"file config/f.TOML":                            absent,
		},
	},
	{
		cases: []string{"git/restore one file"},
		why:   "a restore writes the bytes of the commit, the last line break stays",
		now: map[string]string{
			"file config/routes.yml": "0644 r: 1\n",
		},
	},
	{
		cases: []string{"git/restore over a link"},
		why:   "a link is followed. Exact bytes",
		now: map[string]string{
			"file config/dynamic.yml": absent,
			"file tmp/real.yml":       "0644 a: 1\n",
		},
	},
	{
		cases: []string{"git/restore the same content"},
		why:   "a restore writes the bytes of the commit, the last line break stays",
		now: map[string]string{
			"file config/dynamic.yml": "0644 a: 1\n",
		},
	},
	{
		cases: []string{"git/restore the static config too"},
		why:   "exact bytes, mode and owner are kept, also in the backup",
		now: map[string]string{
			"file backups/backups/traefik.yml.<time 1>.bak": "0600 entryPoints:\n  web:\n    address: \":80\"\nexperimental:\n  plugins:\n    demo:\n      moduleName: github.com/example/demo\n      version: v1.2.3\n    second:\n      moduleName: github.com/example/second\n      version: v0.1.0\n      settings:\n        useUnsafe: true\n",
			"file config/dynamic.yml":                       "0644 a: 1\n",
			"file static/traefik.yml":                       "0600 s: 1\n",
		},
	},
}
