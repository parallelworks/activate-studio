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

## The user guide

`docs/HELP.md` is the in-app Help. A page (`##`) holds at most 900 words, and a paragraph or list item at most 60, with no exceptions; `web/test/helpLength.test.ts` checks it. A page says what a person does and what a message means. Limits few people meet, and the rules at each edge, go to the reference file for that part (`docs/REFERENCE-*.md`, listed in `docs/REFERENCE.md`) or another docs file, linked from the page by the file's name and heading. Name another page of the guide as a link, `[Search](#view=help:search)`; `web/test/helpLinks.test.tsx` checks that each names a page there is.
