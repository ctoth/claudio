# MIT license

Plan: "I want it MIT. contact 'em or whatever you need to do" (Q, 2026-12-31)

- [x] Add the license text: `gh api licenses/mit --jq .body`. Done when `LICENSE` matches GitHub's MIT template. Evidence: diff against the template was empty.
- [x] Read the existing license request: `gh issue view 2 --repo ctoth/claudio --comments`. Done when the PR text answers what it asks. | Evidence: it asks for a LICENSE file, and the PR text closes it
- [x] Push the branch: `git -C C:/Users/Q/code/claudio-mit-license push -u origin docs/mit-license`. Done when the branch is on GitHub. | Evidence: push output shows new branch docs/mit-license
- [ ] Open the PR asking the five contributors to agree: `gh pr create --repo ctoth/claudio --base master --head docs/mit-license`. Done when the PR is open and mentions all five.
- [ ] Get CI green: `gh pr checks <n> --repo ctoth/claudio --watch`. Done when every check passes.
- [ ] Collect the agreements: `gh pr view <n> --repo ctoth/claudio --comments`. Done when all five have agreed in writing.
- [ ] Merge: `gh pr merge <n> --repo ctoth/claudio --merge`. Done when GitHub shows it merged and issue #2 closed.

## Goal

Q wants claudio MIT licensed, and ordered contacting the contributors and whatever else that needs.

## State

`LICENSE` is at the repo root on this branch.

## Decisions and why

- Year 2025 is the year of the first commit; the holder is Christopher Toth.
- Consent is collected in the PR, so the agreement and the license sit together.

## Contributors to hear from

blindndangerous, serrebidev, akj (Andrew), daiverd (David Sexton), tahodev.

## Surprises

- The repo had no license before this. Issue #2 already asks for one.

## Next step

Record each agreement above. If someone declines or does not answer, their surviving
lines (`git blame`) are what would need rewriting.
