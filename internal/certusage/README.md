# certusage

Port of `core/cert_usage.py`: which certificates serve no route, and which resolver is gone from the static config.

Unicode domains are compared in their encoded form (IDNA 2003, as Python). Lists and maps where a text belongs count as their text.

Tests: `testdata/gen.py`, vectors from v1 `rule_host_patterns`, `router_pattern_covers` and `analyze`.
