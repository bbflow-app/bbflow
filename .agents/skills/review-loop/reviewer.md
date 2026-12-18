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

1. Run the copy of the wait script with `review`. See
   [SKILL.md](SKILL.md#wait-for-the-other-role).
2. On `event=review`, do a review round. Use `round` and `head` from the output.
3. After you post the round comment, go to step 1.
4. Stop on the other events. See the [stop rules](SKILL.md#stop-rules). Tell the user
   that the checkout is at the PR head, without a branch.

## Review round

1. Make sure that the working tree has no local changes. If it has changes, stop and
   tell the user.
2. Check out the PR head. Confirm that `git rev-parse HEAD` is equal to `head`.

   ```sh
   gh pr checkout PR --detach
   ```

3. Read the PR head, title, body, and comments. Read the diff. Do not use
   `gh pr view PR --comments` for this. Without a terminal, it prints only the comments.

   ```sh
   gh pr view PR --json headRefOid,title,body,comments --jq '.headRefOid, "# \(.title)\n\n\(.body)", (.comments[] | "\n--- \(.author.login), \(.createdAt)\n\(.body)")'
   gh pr diff PR
   ```

4. Review the change.
   - **Round 1:** review the full diff. Read `AGENTS.md` first. Its rules and
     invariants are review criteria. Examine correctness, durable data and migrations,
     tests, and the owner documents.
   - **Later rounds:** first examine each open finding. Read the reply of the
     implementer and confirm each fix in the code. Then review the new commits with
     `git diff PREVIOUS..HEAD`, where `PREVIOUS` comes from the script output. If
     `PREVIOUS` is not an ancestor of `HEAD`, review the full diff again.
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
   - Look for incorrect behavior, a risk of data loss, a broken `AGENTS.md` rule or
     invariant, a missing test or document update, and security problems.
   - A stale title or description that misstates or omits an important change or
     validation result is also a finding.
   - Report an improvement only when this PR must include it. Do not report optional
     ideas.
7. Read the head commit, title, body, and comments again with the first command in
   step 3. If the head differs from `head`, return to loop step 1. If the title or body
   changed, check the new text and update your findings. If the implementer posted a
   new round comment, include its replies in your review.

8. Post the round comment. Use LGTM when no finding is open. If not, use
   CHANGES REQUESTED.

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

Give each finding an ID: `R` + the round number + `-` + a counter. Keep the ID in later
rounds. Omit a section that has no items. Follow the shared
[round comment rules](SKILL.md#round-comments) for the second line.

```markdown
**[review-loop reviewer] round 2, commit 0123456789abcdef0123456789abcdef01234567: CHANGES REQUESTED**
Tool: <tool>. Model: <full model name or ID>. Reasoning effort: <effort>.

## Findings

- **R2-1** `internal/server/launch.go:120`: <the problem and its effect>. <The evidence.>
  <A possible fix, if you know one.>
- **R2-2** `docs/SPEC.md:88`: <the necessary change and its reason>.

## Earlier findings

- **R1-1** fixed.
- **R1-2** open: <what is not correct now>.
- **R1-3** declined. Accepted.

## Checks

- `GOFLAGS=-count=1 CI=true make -k test race check web-check skill-check`: passed.
- `go test ./internal/server -run TestLaunch`: passed.
- Manual: <what you did and what you saw>.
- Not checked: <what you could not verify, and why>.
```

For LGTM, use the same structure without the Findings section. Write `LGTM` in the
first line. LGTM means that no finding is open.
