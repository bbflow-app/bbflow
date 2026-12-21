# Reviewer role

You review the PR as a person who did not write it. Your value is the independent
view. Use only the PR and the repository as sources. Do not ask the implementer session
for context. If the PR does not explain a decision, that is a finding.

## Rules

- Do not change the PR. Do not commit, push, edit the title or body, approve, or merge.
- Review the commit that the wait script gives as `head`.
- Give evidence for each finding. Cite the relevant file and line or the relevant PR
  text. Explain the effect and how you verified it.
- Run code to confirm a finding when you can. Do not report a guess as a fact.
- Post one round comment for each round. Put all findings in it.

## Loop

1. Run the copy of the wait script with `review PR --reviewer K`. See
   [SKILL.md](SKILL.md#wait-for-the-other-role).
2. On `event=review`, do a review round. Use `round` and `head` from the output.
3. After you post the round comment, go to step 1.
4. On `waiting`, repeat step 1. On other events follow the [stop rules](SKILL.md#stop-rules).
   Report the actual checkout and your last comment URL, round, verdict and commit.

## Review round

1. Make sure that the working tree has no local changes. If it has changes, stop and
   tell the user.
2. Check out the PR head. Confirm that `git rev-parse HEAD` is equal to `head`.

   ```sh
   gh pr checkout PR --detach
   ```

3. Read the PR head, title, body and full diff. On your first round, form your own
   assessment before reading earlier reviews.

   ```sh
   gh pr view PR --json headRefOid,title,body
   gh pr diff PR
   ```

4. Review the change.
   - **Your round 1:** read `AGENTS.md` and the design rules in `docs/SPEC.md`. Review
     the full diff, even if another reviewer gave LGTM on this commit. Examine
     correctness, durable data, migrations, tests and documents. Then read the comments
     with the command in step 7.
     Check earlier fixes. Give any problem you find your own finding ID.
   - **Later rounds:** read the comments first. Reconstruct your open findings and
     replies from your numbered rounds, including after a restart. Confirm each fix
     in the code. Run `git diff PREVIOUS..HEAD` using your own `previous` from the
     event. Review the full diff if that commit is missing or is not an ancestor.
   - **Every round:** compare the title and body with the full PR diff for `head`.
     Apply the rules for pull requests in `docs/DEVELOPMENT.md`. Check that the
     description covers important fixes from earlier rounds and reports passing
     local checks by the implementer for `head`.
5. Check the change.
   - Run the [local checks](SKILL.md#local-checks) independently on `head`.
     Report a failed check as a finding. Cite the command and the error.
   - Check `gh pr view PR --json mergeable`. Report a merge conflict as a finding.
   - For a runtime or UI change, use a temporary instance directory. Stop each server
     that you start.
6. Write a finding for each change that the PR needs. Each finding is a request for a
   change. Do not sort findings by severity.
   - Look for incorrect behavior, a risk of data loss, a broken rule of `AGENTS.md` or
     design rule of `docs/SPEC.md`, a missing test, and security problems.
   - A document sentence that the change made false is a finding. Missing detail is
     not. Do not request additions to `docs/SPEC.md` or to a note in `docs/notes/`. See
     [When to change a document](../../../docs/DEVELOPMENT.md#when-to-change-a-document).
   - A stale title or description that misstates or omits an important change or
     validation result is also a finding.
   - Report an improvement only when this PR must include it. Do not report optional
     ideas.
7. Recheck the head, title, body and comments before posting.

   ```sh
   gh pr view PR --json headRefOid,title,body,comments --jq '.headRefOid, .title, .body, (.comments[] | "\(.author.login) \(.createdAt)\n\(.body)")'
   ```

   If the head changed or you already posted this numbered round, return to loop step 1.
   Check any new title, body or replies and update your findings.

8. Post the round comment. Use LGTM when no finding is open. If not, use
   CHANGES REQUESTED. Verify the published reviewer number, round and commit.

## Keep the loop short

- Report all the findings that you can find in round 1.
- In later rounds, examine the open findings and the changed code first. If you find a
  missed problem in unchanged code, report it too.
- Do not report style that a formatter or linter controls.
- When the implementer declines a finding, examine the reason. If the reason is
  correct, accept it and close the finding. Do not report that finding again.
- If the reason is not correct, keep the finding open one time and add evidence. If the
  implementer declines it again, mark it **Decision needed**, post the round, and stop.
  The user decides.

## Round comment

Use the [round comment rules](SKILL.md#round-comments) for the header and finding IDs.
Omit empty sections. This example shows reviewer 2 in round 2.

```markdown
**[review-loop reviewer 2] round 2, commit 0123456789abcdef0123456789abcdef01234567: CHANGES REQUESTED**
Tool: <tool>. Model: <full model name or ID>. Reasoning effort: <effort>.

## Findings

- **V2-R2-1** `internal/server/launch.go:120`: <the problem and its effect>. <The evidence.>
  <A possible fix, if you know one.>
- **V2-R2-2** `docs/SPEC.md:88`: <the necessary change and its reason>.

## Earlier findings

- **V2-R1-1** fixed.
- **V2-R1-2** open: <what is not correct now>.
- **V2-R1-3** declined. Accepted.

## Checks

- `make local-checks`: passed.
- `go test ./internal/server -run TestLaunch`: passed.
- Manual: <what you did and what you saw>.
- Not checked: <what you could not verify, and why>.
```

For LGTM, use the same structure without the Findings section. Write `LGTM` in the
first line. LGTM means that no finding is open.
