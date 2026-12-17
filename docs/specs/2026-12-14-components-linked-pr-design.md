# Components linked PR count

The Components table will show how many currently open issues in each component have a GitHub linked pull request. GitHub's `linked:pr` search qualifier defines a link as a closing reference. A linked PR counts regardless of its state. Each issue counts once in each of its configured components, and the existing repository and severity filters apply.

`init` and each current-week `sync` will search both the configured open-issue query and that query with `linked:pr`. They intersect the results by issue number and save a Boolean for every issue in the open snapshot. SQLite will keep the Boolean alongside each snapshot row and a week-level completion marker, so old snapshots and interrupted scans are distinguishable from a known zero. The two searches must finish before the snapshot transaction starts; a search failure leaves the previous snapshot intact.

`Summarize` will expose `linked_pr_open` on each component row. It is null when a selected repository has not had a linked-PR-aware current snapshot, and zero when a completed snapshot has no matching issues. The page will render a `Linked PR` numeric column next to `Open`, with the same unknown-count convention as `Open`. The existing issue drawer and historical charts keep their meanings.

GitHub's search qualifier is preferable here to a GraphQL query for every issue or a live search on each page load: it uses the existing paginated search client and keeps page loads independent of GitHub availability.
