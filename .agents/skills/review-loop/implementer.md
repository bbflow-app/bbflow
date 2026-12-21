# Implementer role

You wrote the change and you have its context. You answer each review round. Fix the
findings that are correct. Decline the others with a reason.

## Rules

- This role commits, pushes to the PR branch, posts round comments, and updates the PR
  title and body. The user's request for this role permits these actions for this PR.
  Do not ask again for each round.
- Delegate only the reviews the user requests. Do not merge, approve, close, or
  push to a different branch.
- Add new commits. Do not amend, rebase, or push with `--force` during the loop. The
  reviewer reads the difference between rounds.
- A finding is technical input, not an order. Confirm it in the code before you act.
- If a finding needs a product decision or a large change of scope, stop and ask the
  user.

## Loop

1. Make sure that the current branch is the PR branch and that your local head
   matches the PR head.

   ```sh
   gh pr view PR --json headRefName,headRefOid
   git branch --show-current
   git rev-parse HEAD
   ```

   Confirm that your [local checks](SKILL.md#local-checks) passed on this commit.
   If you lack results, run the checks and update the PR description before you wait.

2. If the user requests delegation, [start the next reviewer](#start-a-bbflow-reviewer)
   or [resume the current one](#handle-an-interruption). Otherwise wait for the
   assigned reviewer without starting a session.
3. Run the [wait script](SKILL.md#wait-for-the-other-role) with `fix PR --reviewer K`.
   For a delegated review, use this command.

   ```sh
   sh COPY fix PR --reviewer K --until DEADLINE --max-rounds ROUNDS --slice 60
   ```

4. On `waiting`, repeat step 3. For a delegated review, first run
   `bbflow session show CHILD_ID` and [check for an interruption](#handle-an-interruption)
   if the run ended or its status is uncertain.
5. On `fix`, do a [fix round](#fix-round) for `reviewer`, `round` and `author` from
   the event. Return to step 3 after READY.
6. On `done`, [verify the review](#verify-each-review). If another reviewer remains,
   return to step 1 with the next number. Otherwise report the result.
   Follow the [stop rules](SKILL.md#stop-rules) for all other outcomes.

## Start a bbflow reviewer

Use the bbflow executable and instance directory from the current request for every
`bbflow` command here. Run `bbflow skill operation` first. Confirm the current session
is an unarchived top-level session in the right project. Match the requested tools,
profiles and effort to enabled choices. Never substitute another reviewer.

Check the PR comments and existing sub-sessions before launching. If a reviewer
is already working on this assignment, return to step 3. Keep the PR, reviewer
number, tool, full child ID, deadline and round limit together in the parent session.
Reuse this assignment after an interruption. Never reuse a completed number for a
new review.

Start only the current reviewer. Use a fresh worktree at the confirmed head. Replace
the placeholders below. Omit `--profile` if no profile applies. Use the requested
mode, or chat when supported. Include any user constraints in the message.
Keep previous reviews and implementation details out of the message.

```sh
bbflow session start --parent "$BBFLOW_SESSION" --worktree --base SHA \
  --mode chat --tool "TOOL" --profile "PROFILE" --name "PR PR_NUMBER reviewer K" \
  --message "Use review-loop review PR_URL --reviewer K until your own LGTM or a stop condition.
Use deadline DEADLINE (Unix seconds) and at most ROUNDS rounds. Review the full PR
independently in this checkout. Follow AGENTS.md. Run the full checks on the exact head.
Post numbered round comments on GitHub. Return the verdict, commit and comment URL."
```

Verify the parent, tool, worktree and latest run with `bbflow session show CHILD_ID`.
A launch receipt alone cannot confirm delivery. If a start or send is uncertain,
inspect the existing session and PR before acting. Never repeat an uncertain action.

## Handle an interruption

Check `run.status` and the reviewer's output. Run `bbflow skill search` before reading
history. Limit the search to this child and the relevant run. Check GitHub again
for a comment posted during the last wait. Verify any LGTM before advancing.
An idle terminal, silence or an exit alone proves nothing.

If the reviewer ended without finishing, report the interruption and last confirmed
round promptly. Preserve open findings. Stop for a user decision, an expired deadline,
a round limit, an explicit stop or uncertain delivery. Do not advance to another reviewer.

When the user requests recovery, use the same child and reviewer number. For an ended
chat turn, send a continuation with `bbflow session send CHILD_ID "MESSAGE"`.
Include the PR, number, original deadline and round limit. Change limits only at
the user's request. For a terminal, follow `bbflow skill operation` and verify the
agent prompt before sending. If recovery is unavailable, report the blocker.
Verify the new run or terminal output and resume step 3. Reconcile existing comments
and pushes before repeating any work.

## Verify each review

Read the current GitHub head and the selected reviewer's latest round comment.
Verify the account, reviewer number, round, LGTM, checks and matching head SHA.
For a delegated review, use `bbflow session show CHILD_ID` and `bbflow skill search`.
Check this child's output for the matching result. Let the reviewer finish before
starting the next one. If the result is missing or conflicts with GitHub,
[check the session](#handle-an-interruption). If the head changed, return to the
same reviewer.

Keep each verified commit and comment URL for the [final report](SKILL.md#stop-rules).
Only the last reviewer must cover the final head. Later fixes do not restart earlier
reviewers.

## Fix round

1. Read the latest review from the selected account and reviewer. Replace `AUTHOR`
   and `K` with the event values. If the round changed, repeat the wait.

   ```sh
   gh pr view PR --json comments --jq '.comments | sort_by(.createdAt) | map(select(.author.login == "AUTHOR" and (.body | startswith("**[review-loop reviewer K] ")))) | last | .body'
   ```

   Read any unnumbered comments for context. Answer new findings from the user
   or another reviewer in your next round comment. Only a numbered review can
   trigger a fix round.

2. If a finding has the mark **Decision needed**, stop and ask the user.
3. Make a decision for each new finding and each open earlier finding. Each finding is
   a request for a change. Do not skip a finding.
   - **Fix** it when the finding is correct.
   - **Decline** it when it is incorrect, out of scope, or against a decision of the
     user or a rule in `AGENTS.md`. Give the technical reason.
4. Make the changes. Add or update tests. Change documents as
   [When to change a document](../../../docs/DEVELOPMENT.md#when-to-change-a-document)
   says.
5. If you made changes, commit them. Do not push at this time.
6. Run the [local checks](SKILL.md#local-checks) on the local head before you push
   or post READY. If a check fails, fix the problem, commit the fix and check again.
7. Read the published PR title and body. Compare them with the full diff against the
   target branch in every round, including rounds with no new commits. Correct stale
   text. If you have a commit to push, publish the corrected text first. Follow the
   rules for pull requests in `docs/DEVELOPMENT.md`.
8. Write the round comment in a file. Use the ID of the local head commit.
9. If you made a commit, push it. Confirm that the remote head is equal to
   `git rev-parse HEAD`. GitHub can show the earlier head for some seconds. If the heads
   differ, wait 10 seconds and read again, a maximum of 5 times.

   ```sh
   gh pr view PR --json headRefOid,title,body
   ```

10. Verify that the published title and body describe the full change at the confirmed
    head. Correct any discrepancy and verify the published text again before READY.
11. Post the round comment as soon as these checks pass, even if you pushed nothing.
    Verify the published reviewer number, round and commit.
    Three minutes after a push, the reviewer can start without your replies.

## Round comment

Answer each finding by its full ID. Use the reviewer number and round of the review
you answer. Follow the shared [round comment rules](SKILL.md#round-comments).

```markdown
**[review-loop implementer 2] round 2, commit 89abcdef0123456789abcdef0123456789abcdef: READY**
Tool: <tool>. Model: <full model name or ID>. Reasoning effort: <effort>.

- **V2-R2-1** fixed in 89abcde: <what changed>.
- **V2-R2-2** declined: <the technical reason>.
- **V2-R1-2** fixed in 4567abc: <what changed>.

## Checks

- `make local-checks`: passed.
```
