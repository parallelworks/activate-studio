# AGENTS.md

## Commit conventions

Use [Conventional Commits](https://www.conventionalcommits.org/) for all commit messages:

```
<type>(<optional scope>): <description>
```

Common types: `feat`, `fix`, `docs`, `chore`, `refactor`, `test`, `ci`, `perf`.

Examples:

- `feat(api): add pool status endpoint`
- `fix: handle missing index without blanking the app`
- `docs: document local development setup`

## Pull requests and releases

Follow [`docs/RELEASING.md`](docs/RELEASING.md): one pull request per change, update a branch only on a conflict, documentation in the same pull request, squash merge on green with the subject ending in `(#N)`, and one person releasing at a time. Leave `CHANGELOG.md` to the release.
