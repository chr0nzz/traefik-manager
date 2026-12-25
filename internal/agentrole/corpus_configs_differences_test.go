package agentrole

func init() {
	differences = append(differences, configDifferences...)
}

var configDifferences = []difference{
	{
		cases: []string{"backups/create from a folder"},
		why:   "mode and owner are kept, also in the backup",
		now: map[string]string{
			"file backups/backups/b.yaml.<time 1>.bak": "0600 http:\n  routers:\n    other:\n      rule: Host(`other.example.test`)\n      service: other\n  services:\n    other:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.6:80\n",
		},
	},
	{
		cases: []string{"backups/create in a read-only folder"},
		why:   "a backup that could not be written is an error",
		now: map[string]string{
			"1.body":   `{"code":"backup_failed","error":"backup failed: 0 of 1 files saved, not saved: dynamic.yml: open <D>/backups/backups/dynamic.yml.<time>.bak: permission denied","ok":false,"params":{"detail":"0 of 1 files saved, not saved: dynamic.yml: open <D>/backups/backups/dynamic.yml.<time>.bak: permission denied"}}`,
			"1.status": "500",
		},
	},
	{
		cases: []string{"backups/create twice in one second"},
		why:   "a backup never replaces another one",
		now: map[string]string{
			"2.body": `{"count":1,"name":"dynamic.yml.<time 2>.bak","ok":true}`,
			"file backups/backups/dynamic.yml.<time 1>.bak": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n",
			"file backups/backups/dynamic.yml.<time 2>.bak": "0644 a: 2\n",
		},
	},
	{
		cases: []string{"backups/create with an unreadable file"},
		why:   "a file that is missing in the backup is an error, the others are still saved",
		now: map[string]string{
			"1.body":   `{"code":"backup_failed","error":"backup failed: 1 of 2 files saved, not saved: secret.yml: open <D>/config/secret.yml: permission denied","ok":false,"params":{"detail":"1 of 2 files saved, not saved: secret.yml: open <D>/config/secret.yml: permission denied"}}`,
			"1.status": "500",
		},
	},
	{
		cases: []string{"backups/restore a private file"},
		why:   "mode and owner are kept, also in the backup",
		now: map[string]string{
			"file backups/backups/dynamic.yml.<time 1>.bak": "0600 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n",
			"file config/dynamic.yml":                       "0600 old: true\n",
		},
	},
	{
		cases: []string{"backups/restore into a read-only folder"},
		why:   "written like on the host (fileio.WriteThrough): a writable file in a read-only folder is written in place",
		now: map[string]string{
			"1.body":                  `{"ok":true}`,
			"1.status":                "200",
			"file config/dynamic.yml": "0644 old: true\n",
		},
	},
	{
		cases: []string{"backups/restore over a link"},
		why:   "a link is followed",
		now: map[string]string{
			"file config/dynamic.yml": absent,
			"file tmp/real.yml":       "0644 old: true\n",
		},
	},
	{
		cases: []string{"configs/one file: a link"},
		why:   "a link is followed",
		now: map[string]string{
			"file config/routes.yml": absent,
			"file tmp/real.yml":      "0644 http:\n  routers: {}\n",
		},
	},
	{
		cases: []string{"configs/read a folder"},
		why:   "unreadable files are listed, and links only lead to config files",
		now: map[string]string{
			"events": "storage: <D>/config/away.yml is not used: it is a link to a file that is not a config file\nstorage: <D>/config/dangling.yml is not used: it is a link to a file that is not a config file",
			"1.body": "{\"files\":[{\"content\":\"a: 1\\n\",\"name\":\".hidden.yml\"},{\"content\":\"http:\\n  routers:\\n    other:\\n      rule: Host(`other.example.test`)\\n      service: other\\n  services:\\n    other:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.6:80\\n\",\"name\":\"a.yaml\"},{\"content\":\"# routes of the example\\nhttp:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"name\":\"b.yml\"},{\"content\":\"a: [\\n\",\"name\":\"broken.yml\"},{\"content\":\"a: 1\\r\\nb: 2\\r\\n\",\"name\":\"crlf.yml\"},{\"content\":\"\",\"name\":\"empty.yml\"},{\"content\":\"a: \ufffd\\n\",\"name\":\"latin.yml\"},{\"content\":\"# routes of the example\\nhttp:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"name\":\"link.yml\"},{\"content\":\"a: {{ env \\\"X\\\" }}\\n# <b> & \\u2028\\n\",\"name\":\"templates.yml\"}],\"single\":false,\"unreadable\":[{\"code\":\"file_unreadable\",\"error\":\"could not read away.yml: open <D>/config/away.yml: it is a link to a file that is not a config file\",\"name\":\"away.yml\",\"params\":{\"detail\":\"open <D>/config/away.yml: it is a link to a file that is not a config file\",\"file\":\"away.yml\"}},{\"code\":\"file_unreadable\",\"error\":\"could not read dangling.yml: open <D>/config/dangling.yml: it is a link to a file that is not a config file\",\"name\":\"dangling.yml\",\"params\":{\"detail\":\"open <D>/config/dangling.yml: it is a link to a file that is not a config file\",\"file\":\"dangling.yml\"}}]}",
		},
	},
	{
		cases: []string{"configs/read a folder with an unreadable file"},
		why:   "unreadable files are listed beside the others",
		now: map[string]string{
			"1.body": "{\"files\":[{\"content\":\"# routes of the example\\nhttp:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"name\":\"dynamic.yml\"}],\"single\":false,\"unreadable\":[{\"code\":\"file_unreadable\",\"error\":\"could not read secret.yml: open <D>/config/secret.yml: permission denied\",\"name\":\"secret.yml\",\"params\":{\"detail\":\"open <D>/config/secret.yml: permission denied\",\"file\":\"secret.yml\"}}]}",
		},
	},
	{
		cases: []string{"configs/replace a link"},
		why:   "a link is followed",
		now: map[string]string{
			"file config/dynamic.yml": absent,
			"file tmp/real.yml":       "0644 http:\n  routers: {}\n",
		},
	},
	{
		cases: []string{"configs/replace a private file"},
		why:   "mode and owner are kept, also in the backup",
		now: map[string]string{
			"file backups/backups/dynamic.yml.<time 1>.bak": "0600 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n",
			"file config/dynamic.yml":                       "0600 http:\n  routers: {}\n",
		},
	},
	{
		cases: []string{"configs/two writes in one second"},
		why:   "a backup never replaces another one",
		now: map[string]string{
			"file backups/backups/dynamic.yml.<time 1>.bak": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n",
			"file backups/backups/dynamic.yml.<time 2>.bak": "0644 a: 1\n",
		},
	},
	{
		cases: []string{"configs/write into a read-only folder"},
		why:   "written like on the host (fileio.WriteThrough): a writable file in a read-only folder is written in place",
		now: map[string]string{
			"1.body":                  `{"ok":true}`,
			"1.status":                "200",
			"file config/dynamic.yml": "0644 http:\n  routers: {}\n",
		},
	},
	{
		cases: []string{"rawroutes/read"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"1.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"9e50b666cd911d23\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
			"2.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"9e50b666cd911d23\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
			"3.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"9e50b666cd911d23\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
		},
	},
	{
		cases: []string{"rawroutes/read a router that is no map"},
		why:   "raw editor: refused with the reason and the place",
		now: map[string]string{
			"1.body":   `{"code":"raw_section_form","error":"web on line 3 of dynamic.yml is not a plain map of entries, so it cannot be edited here. Edit the file itself.","ok":false,"params":{"file":"dynamic.yml","line":3,"name":"web"}}`,
			"1.status": "409",
			"2.body":   `{"code":"raw_section_form","error":"empty on line 4 of dynamic.yml is not a plain map of entries, so it cannot be edited here. Edit the file itself.","ok":false,"params":{"file":"dynamic.yml","line":4,"name":"empty"}}`,
			"2.status": "409",
		},
	},
	{
		cases: []string{"rawroutes/read beside broken and unreadable files"},
		why:   "raw YAML form: refused with the reason and the place",
		now: map[string]string{
			"1.body":   "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"9e50b666cd911d23\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
			"2.body":   `{"code":"raw_file_broken","error":"a.yml cannot be edited here: it is not valid YAML. Line 1: did not find expected node content","ok":false,"params":{"detail":"did not find expected node content","file":"a.yml","line":1}}`,
			"2.status": "409",
			"3.body":   `{"code":"raw_file_unreadable","error":"b.yml cannot be read. It is not a normal file, or its permissions do not allow it.","ok":false,"params":{"file":"b.yml"}}`,
			"3.status": "409",
		},
	},
	{
		cases: []string{"rawroutes/read one file"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"1.body": "{\"configFile\":\"routes.yml\",\"fingerprints\":{\"routes.yml\":\"9e50b666cd911d23\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
			"2.body": "{\"configFile\":\"routes.yml\",\"fingerprints\":{\"routes.yml\":\"9e50b666cd911d23\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
		},
	},
	{
		cases: []string{"rawroutes/read templates"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"1.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"62377c5a91e7b74e\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`{{ env \\\"NAME\\\" }}.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
		},
	},
	{
		cases: []string{"rawroutes/read what is not there"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"4.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"9e50b666cd911d23\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`)\\n      service: web\\n      entryPoints: [websecure]\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.5:80\\n\",\"warnings\":[]}",
		},
	},
	{
		cases: []string{"rawroutes/read with everything it uses"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"1.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"70425e1a5f5c448e\",\"shared.yml\":\"74fe59586dd2a37f\"},\"origins\":{\"http\":{\"middlewares\":{\"auth\":\"shared.yml\",\"chain\":\"shared.yml\",\"local\":\"dynamic.yml\"},\"serversTransports\":{\"relaxed\":\"shared.yml\"}},\"tls\":{\"options\":{\"strict\":\"shared.yml\"}}},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`web.example.test`) # the rule\\n      service: web\\n      middlewares: [auth, local, remote@docker, chain@file]\\n      tls:\\n        options: strict\\n  services:\\n    web:\\n      loadBalancer:\\n        serversTransport: relaxed\\n        servers:\\n          - url: \\\"http://10.0.0.5:80\\\"\\n  serversTransports:\\n    relaxed:\\n      insecureSkipVerify: true\\n  middlewares:\\n    auth:\\n      basicAuth:\\n        users: [\\\"someone:$apr1$made$up\\\"]\\n    local:\\n      headers:\\n        customRequestHeaders:\\n          X-Test: \\\"yes\\\"\\n    chain:\\n      chain:\\n        middlewares: [auth, nowhere]\\ntls:\\n  options:\\n    strict:\\n      minVersion: VersionTLS13\\n\",\"warnings\":[{\"file\":\"shared.yml\",\"kind\":\"middlewares\",\"missing\":\"nowhere\",\"name\":\"chain\"}]}",
			"2.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"70425e1a5f5c448e\",\"shared.yml\":\"74fe59586dd2a37f\"},\"origins\":{\"http\":{\"serversTransports\":{\"relaxed\":\"shared.yml\"}}},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    second:\\n      rule: Host(`second.example.test`)\\n      service: web\\n  services:\\n    web:\\n      loadBalancer:\\n        serversTransport: relaxed\\n        servers:\\n          - url: \\\"http://10.0.0.5:80\\\"\\n  serversTransports:\\n    relaxed:\\n      insecureSkipVerify: true\\n\",\"warnings\":[]}",
			"3.body": "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"70425e1a5f5c448e\"},\"origins\":{},\"proto\":\"tcp\",\"raw\":\"tcp:\\n  routers:\\n    db:\\n      rule: HostSNI(`*`)\\n      service: db\\n  services:\\n    db:\\n      loadBalancer:\\n        servers:\\n          - address: 10.0.0.7:5432\\n\",\"warnings\":[]}",
			"4.body": `{"configFile":"dynamic.yml","fingerprints":{"dynamic.yml":"70425e1a5f5c448e"},"origins":{},"proto":"udp","raw":"udp:\n  routers:\n    dns:\n      service: dns\n  services:\n    dns:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.8:53\n","warnings":[]}`,
			"5.body": "{\"configFile\":\"shared.yml\",\"fingerprints\":{\"shared.yml\":\"74fe59586dd2a37f\"},\"origins\":{\"http\":{\"middlewares\":{\"auth\":\"shared.yml\"}}},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    third:\\n      rule: Host(`third.example.test`)\\n      service: third\\n      middlewares: [auth]\\n  services:\\n    third:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.9:80\\n  middlewares:\\n    auth:\\n      basicAuth:\\n        users: [\\\"someone:$apr1$made$up\\\"]\\n\",\"warnings\":[]}",
			"6.body": "{\"configFile\":\"shared.yml\",\"fingerprints\":{\"shared.yml\":\"74fe59586dd2a37f\"},\"origins\":{\"http\":{\"middlewares\":{\"auth\":\"shared.yml\"}}},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    third:\\n      rule: Host(`third.example.test`)\\n      service: third\\n      middlewares: [auth]\\n  services:\\n    third:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.9:80\\n  middlewares:\\n    auth:\\n      basicAuth:\\n        users: [\\\"someone:$apr1$made$up\\\"]\\n\",\"warnings\":[]}",
		},
	},
	{
		cases: []string{"rawroutes/save"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"2.body":                  "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"aefcd33e13e52e10\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    web:\\n      rule: Host(`changed.example.test`)\\n      service: web\\n  services:\\n    web:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.99:80\\n\",\"warnings\":[]}",
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`changed.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save a new name"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"3.body":                  "{\"configFile\":\"dynamic.yml\",\"fingerprints\":{\"dynamic.yml\":\"721bc9a6f009ed7e\"},\"origins\":{},\"proto\":\"http\",\"raw\":\"http:\\n  routers:\\n    fresh:\\n      rule: Host(`web.example.test`)\\n      service: fresh\\n  services:\\n    fresh:\\n      loadBalancer:\\n        servers:\\n          - url: http://10.0.0.99:80\\n\",\"warnings\":[]}",
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    fresh:\n      rule: Host(`web.example.test`)\n      service: fresh\n  services:\n    fresh:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save a private file"},
		why:   "mode and owner are kept, and the raw YAML form",
		now: map[string]string{
			"file backups/backups/dynamic.yml.<time 1>.bak": "0600 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n",
			"file config/dynamic.yml":                       "0600 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`changed.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save a renamed copy"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 http:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      middlewares: [copy]\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n  middlewares:\n    copy:\n      basicAuth:\n        users: [\"someone:$apr1$made$up\"]\n",
		},
	},
	{
		cases: []string{"rawroutes/save an unknown route"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      entryPoints: [websecure]\n    none:\n      rule: Host(`none.example.test`)\n      service: none\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n    none:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save by file"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/b.yml": "0644 http:\n  routers:\n    other:\n      rule: Host(`changed.example.test`)\n      service: other\n  services:\n    other:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save drops comments and sorts"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 # the example with everything a route can use\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`) # the rule\n      service: web\n      middlewares: [auth, local, remote@docker, chain@file]\n      tls:\n        options: strict\n    second:\n      rule: Host(`second.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        serversTransport: relaxed\n        servers:\n          - url: \"http://10.0.0.5:80\"\n  middlewares:\n    local:\n      headers:\n        customRequestHeaders:\n          X-Test: \"yes\"\ntcp:\n  routers:\n    db:\n      rule: HostSNI(`*`)\n      service: db\n  services:\n    db:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.70:5432\nudp:\n  routers:\n    dns:\n      service: dns\n  services:\n    dns:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.8:53\n",
		},
	},
	{
		cases: []string{"rawroutes/save into a broken file"},
		why:   "raw editor: refused with the reason and the place",
		now: map[string]string{
			"1.body":   `{"code":"raw_file_broken","error":"dynamic.yml cannot be edited here: it is not valid YAML. Line 1: did not find expected node content","ok":false,"params":{"detail":"did not find expected node content","file":"dynamic.yml","line":1}}`,
			"2.body":   `{"code":"raw_file_broken","error":"dynamic.yml cannot be edited here: it is not valid YAML. Line 1: did not find expected node content","ok":false,"params":{"detail":"did not find expected node content","file":"dynamic.yml","line":1}}`,
			"2.status": "409",
		},
	},
	{
		cases: []string{"rawroutes/save into a new file"},
		why:   "only listed config files",
		now: map[string]string{
			"1.body":              `{"code":"raw_file_unlisted","error":"new.yml is not one of the config files, so nothing was saved.","ok":false,"params":{"file":"new.yml"}}`,
			"1.status":            "409",
			"file config/new.yml": absent,
		},
	},
	{
		cases: []string{"rawroutes/save into a read-only folder"},
		why:   "written like on the host (fileio.WriteThrough): a writable file in a read-only folder is written in place",
		now: map[string]string{
			"1.body":                  `{"ok":true}`,
			"1.status":                "200",
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`changed.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save into a script"},
		why:   "only listed config files",
		now: map[string]string{
			"1.body":              `{"code":"raw_file_unlisted","error":"evil.sh is not one of the config files, so nothing was saved.","ok":false,"params":{"file":"evil.sh"}}`,
			"1.status":            "409",
			"file config/evil.sh": absent,
		},
	},
	{
		cases: []string{"rawroutes/save into a store"},
		why:   "only listed config files",
		now: map[string]string{
			"1.body":               `{"code":"raw_file_unlisted","error":"acme.json is not one of the config files, so nothing was saved.","ok":false,"params":{"file":"acme.json"}}`,
			"1.status":             "409",
			"file backups/backups": absent,
			"file backups/backups/acme.json.<time 1>.bak": absent,
			"file config/acme.json":                       absent,
		},
	},
	{
		cases: []string{"rawroutes/save into an empty file"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 http:\n  routers:\n    web:\n      rule: Host(`changed.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save into an unreadable file"},
		why:   "raw editor: refused with the reason and the place",
		now: map[string]string{
			"1.body":   `{"code":"raw_file_unreadable","error":"dynamic.yml cannot be read. It is not a normal file, or its permissions do not allow it.","ok":false,"params":{"file":"dynamic.yml"}}`,
			"1.status": "409",
			"2.body":   `{"code":"raw_file_unreadable","error":"dynamic.yml cannot be read. It is not a normal file, or its permissions do not allow it.","ok":false,"params":{"file":"dynamic.yml"}}`,
			"2.status": "409",
		},
	},
	{
		cases: []string{"rawroutes/save invalid YAML"},
		why:   "raw editor: refused with the reason and the place",
		now: map[string]string{
			"1.body": `{"code":"invalid_yaml","error":"invalid YAML: line 1: did not find expected node content","ok":false,"params":{"detail":"line 1: did not find expected node content"}}`,
			"2.body": `{"code":"invalid_yaml","error":"invalid YAML: Expected a YAML mapping","ok":false,"params":{"detail":"Expected a YAML mapping"}}`,
			"3.body": `{"code":"invalid_yaml","error":"invalid YAML: Expected a YAML mapping","ok":false,"params":{"detail":"Expected a YAML mapping"}}`,
			"4.body": `{"code":"invalid_yaml","error":"invalid YAML: a is there twice, on line 1 and on line 2","ok":false,"params":{"detail":"a is there twice, on line 1 and on line 2"}}`,
		},
	},
	{
		cases: []string{"rawroutes/save names of other providers"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: api@internal\n      middlewares: [some@docker]\n",
		},
	},
	{
		cases: []string{"rawroutes/save one file"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/routes.yml": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`changed.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save only a comment"},
		why:   "raw editor: a text without a route deletes nothing",
		now: map[string]string{
			"1.body":               `{"code":"invalid_yaml","error":"invalid YAML: Expected a YAML mapping","ok":false,"params":{"detail":"Expected a YAML mapping"}}`,
			"1.status":             "400",
			"file backups/backups": absent,
			"file backups/backups/dynamic.yml.<time 1>.bak": absent,
			"file config/dynamic.yml":                       absent,
		},
	},
	{
		cases: []string{"rawroutes/save onto a taken name"},
		why:   "raw editor: a taken name is refused",
		now: map[string]string{
			"1.body":               `{"code":"raw_route_taken","error":"A route named web already exists in dynamic.yml, so nothing was saved. Choose another name.","ok":false,"params":{"file":"dynamic.yml","name":"web"}}`,
			"1.status":             "409",
			"file backups/backups": absent,
			"file backups/backups/dynamic.yml.<time 1>.bak": absent,
			"file config/dynamic.yml":                       absent,
		},
	},
	{
		cases: []string{"rawroutes/save templates"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`{{ env \"NAME\" }}.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: 'http://{{ env \"IP\" }}:80'\n",
		},
	},
	{
		cases: []string{"rawroutes/save through a link"},
		why:   "a link is followed, and the raw YAML form",
		now: map[string]string{
			"file config/dynamic.yml": absent,
			"file tmp/real.yml":       "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`changed.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save unknown TLS options"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 # routes of the example\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n      tls:\n        options: default\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n",
		},
	},
	{
		cases: []string{"rawroutes/save with a changed shared part"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": absent,
			"file config/shared.yml":  "0644 # shared parts\nhttp:\n  routers:\n    third:\n      rule: Host(`third.example.test`)\n      service: third\n      middlewares: [auth]\n  services:\n    third:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.9:80\n  middlewares:\n    auth:\n      basicAuth:\n        users: [\"other:$apr1$made$up\"]\n    chain:\n      chain:\n        middlewares: [auth, nowhere]\n  serversTransports:\n    relaxed:\n      insecureSkipVerify: true\ntls:\n  options:\n    strict:\n      minVersion: VersionTLS13\n",
		},
	},
	{
		cases: []string{"rawroutes/save with an unchanged shared part"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": absent,
		},
	},
	{
		cases: []string{"rawroutes/save without a backup"},
		why:   "raw editor: refused with the reason and the place",
		now: map[string]string{
			"1.body":   `{"code":"raw_backup_folder","error":"No backup can be written to the backup folder, so nothing was saved.","ok":false}`,
			"1.status": "409",
			"events":   `backup: pre-write backup for route "web" failed: No backup can be written to the backup folder, so nothing was saved.`,
		},
	},
	{
		cases: []string{"rawroutes/save without the service another route uses"},
		why:   "the raw YAML form, comments and order stay",
		now: map[string]string{
			"file config/dynamic.yml": "0644 # the example with everything a route can use\nhttp:\n  routers:\n    web:\n      rule: Host(`web.example.test`) # the rule\n      service: web\n      middlewares: [auth, local, remote@docker, chain@file]\n      tls:\n        options: strict\n    second:\n      rule: Host(`changed.example.test`)\n      service: third\n  services:\n    web:\n      loadBalancer:\n        serversTransport: relaxed\n        servers:\n          - url: \"http://10.0.0.5:80\"\n  middlewares:\n    local:\n      headers:\n        customRequestHeaders:\n          X-Test: \"yes\"\ntcp:\n  routers:\n    db:\n      rule: HostSNI(`*`)\n      service: db\n  services:\n    db:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.7:5432\nudp:\n  routers:\n    dns:\n      service: dns\n  services:\n    dns:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.8:53\n",
		},
	},
	{
		cases: []string{"static/a read-only file in a read-only folder"},
		why:   "mode and owner are kept, also in the backup",
		now: map[string]string{
			"file backups/backups/traefik.yml.<time 1>.bak": "0444 entryPoints:\n  web:\n    address: \":80\"\nexperimental:\n  plugins:\n    demo:\n      moduleName: github.com/example/demo\n      version: v1.2.3\n    second:\n      moduleName: github.com/example/second\n      version: v0.1.0\n      settings:\n        useUnsafe: true\n",
		},
	},
	{
		cases: []string{"static/a read-only folder"},
		why:   "written like on the host (fileio.WriteThrough): a writable file in a read-only folder is written in place",
		now: map[string]string{
			"1.body":                  `{"ok":true}`,
			"1.status":                "200",
			"file static/traefik.yml": "0644 entryPoints:\n  web:\n    address: \":80\"\nexperimental:\n  plugins:\n    demo:\n      moduleName: github.com/example/demo\n      version: v1.2.3\n    second:\n      moduleName: github.com/example/second\n      version: v0.1.0\n      settings:\n        useUnsafe: true\n# more\n",
		},
	},
	{
		cases: []string{"static/write a link"},
		why:   "a link is followed",
		now: map[string]string{
			"file static/traefik.yml": absent,
			"file tmp/real.yml":       "0644 a: 2\n",
		},
	},
	{
		cases: []string{"static/write a list"},
		why:   "the static config must be a map",
		now: map[string]string{
			"1.body":               `{"code":"invalid_yaml","error":"invalid YAML: the static config is not a map of sections","ok":false,"params":{"detail":"the static config is not a map of sections"}}`,
			"1.status":             "400",
			"file backups/backups": absent,
			"file backups/backups/traefik.yml.<time 1>.bak": absent,
			"file static/traefik.yml":                       absent,
		},
	},
	{
		cases: []string{"static/write a private file"},
		why:   "mode and owner are kept, also in the backup",
		now: map[string]string{
			"file backups/backups/traefik.yml.<time 1>.bak": "0600 a: 1\n",
			"file static/traefik.yml":                       "0600 a: 2\n",
		},
	},
	{
		cases: []string{"static/write plain text"},
		why:   "the static config must be a map",
		now: map[string]string{
			"1.body":               `{"code":"invalid_yaml","error":"invalid YAML: the static config is not a map of sections","ok":false,"params":{"detail":"the static config is not a map of sections"}}`,
			"1.status":             "400",
			"file backups/backups": absent,
			"file backups/backups/traefik.yml.<time 1>.bak": absent,
			"file static/traefik.yml":                       absent,
		},
	},
}
