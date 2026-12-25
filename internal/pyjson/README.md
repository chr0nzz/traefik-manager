# pyjson

JSON values read and written like Python's `json`, without any host code, so the agent can use it.

| Go | Python |
|---|---|
| `DecodeValue`, `MaxDepth`, `ErrTooDeep` | `json.loads` into the value types of `yamlrt`, 500 levels at most |
| `Dump` | `json.dumps` with its default settings |
| `Error` | Text of `json.JSONDecodeError` |
| `HasPythonExtras`, `HasSurrogateEscape` | Input Python reads and Go does not |

`internal/flaskjson` and `internal/notify` keep their old names for it.
