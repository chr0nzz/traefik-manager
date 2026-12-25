# agent-v1

The last v1 agent, for tests only. v2 hosts keep managing v1 agents, and the v2 agent must answer like this one. Never in an image, never in a release (`contract/` is in `.dockerignore`, `Dockerfile.agent.dockerignore` lists only what the agent needs).

| | |
|---|---|
| Which commit | `python -I contract/tools/agent_v1.py --check` (also in CI) |
| Take a newer one | `python -I contract/tools/agent_v1.py --refresh <commit>`, then `go run ./internal/agentcorpus/gen` |
| Licence | GPL-3.0, as the rest of this repository |
| Never | Edit a file here by hand: the check fails |
| Tests of the agent | Not copied. Mapped to v2 tests in `contract/test-ledger.md` |
