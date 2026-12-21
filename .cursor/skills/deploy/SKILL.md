---
name: deploy
description: Commit all project changes, push main, and create and push the next v0.1.x release tag. Use when the user invokes /deploy or asks to deploy, release, commit everything, push main, and tag.
disable-model-invocation: true
---

# Deploy

Invoking `/deploy` is an explicit request to commit, push `main`, tag, and push the tag. Run the full workflow without asking for extra confirmation.

## Safety

- Stay on `main`. Stop if the current branch is not `main`.
- Never update git config, skip hooks, amend, or force-push.
- Never commit secrets: `.env`, `config.yaml`, `**/secrets/`, API keys, or credentials.
- Do not push any branch other than `main`.

## Workflow

Copy this checklist and complete it in order:

```
- [ ] Inspect status, diff, log, tags, and remotes
- [ ] Commit all safe project changes
- [ ] Push origin main
- [ ] Create and push the next annotated tag
- [ ] Verify remote branch and tag
```

### 1. Inspect

Run these in parallel:

- `git status` and `git status -u`
- `git diff` and `git diff --cached`
- `git log -8 --oneline --decorate`
- `git tag --sort=-v:refname`
- `git branch -vv` and `git remote -v`

Draft a one-sentence commit message in this repo's style: sentence case, why-focused, no conventional-commit prefix.

Examples:

- `Match Lidarr tracks named with artist and album prefixes, and allow canceling downloads from the transfer list.`
- `Show outgoing uploads and a denser transfer table, and verify Soulseek share publication and peer reachability.`

If the working tree is clean and `HEAD` is already tagged, stop and report that there is nothing to deploy.

### 2. Commit

Stage every safe modified, deleted, and untracked project file. Leave ignored secrets unstaged.

On Windows PowerShell:

```powershell
git add <files>
git commit -m @"
Commit message here.
"@
git status
```

If a hook rejects the commit, fix the issue and create a new commit. Do not amend.

If there is nothing to commit but `HEAD` is untagged or unpushed, skip the commit and continue.

### 3. Push main

```powershell
git push origin main
```

Stop if the push fails.

### 4. Tag and push the tag

Use the next patch after the latest `vMAJOR.MINOR.PATCH` tag. Example: `v0.1.9` becomes `v0.1.10`. If the user names a tag, use that instead.

Previous tags are annotated with `Release vX.Y.Z`.

```powershell
git tag -a v0.1.10 -m "Release v0.1.10"
git push origin v0.1.10
```

Pushing a `v*` tag starts the Synology release workflow.

### 5. Verify

Confirm:

- `git status` shows `main` up to date with `origin/main` and a clean tree
- `git log -1 --oneline --decorate` shows the new commit and tag
- `git ls-remote --tags origin <tag>` lists the pushed tag

Report the commit hash, commit message, branch, and tag.
