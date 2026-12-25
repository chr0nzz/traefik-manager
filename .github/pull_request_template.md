> [!IMPORTANT]
> **This PR must target `dev`** (version 2), or `v1-dev` for a fix of version 1. `main` only moves on releases. If the base branch above says `main`, change it (the base dropdown next to the PR title).

## Summary

<!-- What does this PR do? Link the issue it addresses if applicable. -->

Closes #

## Type of change

- [ ] Bug fix
- [ ] New feature
- [ ] Docs update
- [ ] Refactor / cleanup

## Testing

<!-- How did you test this? What scenarios did you verify? -->

- [ ] Tested with a real Traefik instance
- [ ] Tested the affected tab/feature end-to-end

## Security

For a vulnerability that is not fixed yet, stop here and report it privately: see [SECURITY.md](https://github.com/chr0nzz/traefik-manager/security/policy).

- [ ] No secrets, tokens or keys in code, logs, responses or test data
- [ ] New or changed routes: checked who can call them (session, API key, agent key, auth off) and tested a refused call
- [ ] User input (paths, URLs, names, YAML) is validated on the host and in `internal/agentrole/`
- [ ] Compose and docs examples give only the access they need
- [ ] Not applicable: the change cannot affect any of these

## Checklist

- [ ] PR targets `dev`, or `v1-dev` for a fix of version 1 (never `main`)
- [ ] New or changed texts are marked for translation and `locale/` is updated
- [ ] Updated relevant docs in `docs/` if behaviour changed
- [ ] No commented-out code or debug statements left in
