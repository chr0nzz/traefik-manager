package agentrole

type difference struct {
	cases []string
	why   string
	now   map[string]string
}

const (
	noKeyFile    = `{"code":"keys_unreadable","error":"the agent cannot read its API key file, nothing was changed: open <D>/backups/api_keys.json: permission denied","ok":false,"params":{"detail":"open <D>/backups/api_keys.json: permission denied"}}`
	needsMainKey = `{"code":"main_key_required","error":"Only the main key of this agent (TMA_API_KEY) can create or delete API keys. This request used an extra key.","ok":false}`
	keysAsBefore = "0600 " + `[
  {
    "id": "phone",
    "name": "phone",
    "key_hash":"<hash>",
    "created_at": "2025-02-03T04:05:06Z",
    "last_used_at": "<now>"
  },
  {
    "id": "other",
    "name": "other",
    "key_hash": "00",
    "created_at": "2025-02-03T04:05:06Z",
    "last_used_at": "2025-02-04T04:05:06Z"
  }
]`
)

var differences = []difference{
	{
		cases: []string{"server/an unreadable key file"},
		why:   "an unreadable key file is never replaced",
		now: map[string]string{
			"1.status": "503", "1.body": noKeyFile, "2.status": "503", "2.body": noKeyFile, "file backups/api_keys.json": absent,
			"events": "storage: The API key file <D>/backups/api_keys.json cannot be read (open <D>/backups/api_keys.json: permission denied). Only the main key works and keys cannot be changed until the agent can read it",
		},
	},
	{
		cases: []string{"server/a key file that cannot be written"},
		why:   "a key is only deleted when the file says so",
		now: map[string]string{
			"1.status": "500",
			"1.body":   `{"code":"key_delete_failed","error":"the key still works, it could not be deleted: open <D>/backups/api_keys.json.tmp-<n>: permission denied","ok":false,"params":{"detail":"open <D>/backups/api_keys.json.tmp-<n>: permission denied"}}`,
			"2.body":   `{"keys":[{"created_at":"2025-02-03T04:05:06Z","id":"phone","name":"phone"},{"created_at":"2025-02-03T04:05:06Z","id":"other","last_used_at":"2025-02-04T04:05:06Z","name":"other"}]}`,
			"3.body":   `{"code":"key_create_failed","error":"failed to create key: open <D>/backups/api_keys.json.tmp-<n>: permission denied","ok":false,"params":{"detail":"open <D>/backups/api_keys.json.tmp-<n>: permission denied"}}`,
		},
	},
	{
		cases: []string{"server/an extra key makes a key"},
		why:   "only the main key manages keys",
		now:   map[string]string{"1.status": "403", "1.body": needsMainKey, "file backups/api_keys.json": keysAsBefore},
	},
	{
		cases: []string{"server/an extra key deletes a key"},
		why:   "only the main key manages keys",
		now: map[string]string{
			"1.status": "403", "1.body": needsMainKey, "file backups/api_keys.json": keysAsBefore,
			"2.body": `{"keys":[{"created_at":"2025-02-03T04:05:06Z","id":"phone","last_used_at":"<now>","name":"phone"},{"created_at":"2025-02-03T04:05:06Z","id":"other","last_used_at":"2025-02-04T04:05:06Z","name":"other"}]}`,
		},
	},
	{
		cases: []string{"server/the rate limit"},
		why:   "the main key has 20 characters or more: a wrong or missing key counts in its own limit and never uses up the one of a right key",
		now:   map[string]string{"4.status": "200", "4.body": `{"keys":[]}`, "5.status": "401", "5.body": `{"code":"unauthorized","error":"unauthorized","ok":false}`},
	},
	{
		cases: []string{"server/a broken key file"},
		why:   "a key file moved aside is also an event",
		now: map[string]string{
			"events": "storage: The API key file <D>/backups/api_keys.json is not valid JSON (invalid character 'b' looking for beginning of object key string). It was moved to <D>/backups/api_keys.json.corrupt-<now> and the agent started without extra keys",
		},
	},
}
