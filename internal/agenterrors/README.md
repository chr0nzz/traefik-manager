# agenterrors

Port of `core/agent_errors.py`: translates the `code`, `params` and `reason_code` of an agent answer. English callers get the agent's own text.

`messages.json` holds the texts of v1 and the codes that are new in v2. `testdata/gen.py` checks that every text of v1 is still in it and writes the vectors. New codes: `testdata/vectors-new.json`.

`raw.json` holds the codes of the raw route editor and of the curve name check that v1 does not have. It is written by hand. `Render` gives the text of a code for the host and for an agent.
