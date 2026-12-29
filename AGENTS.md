# Agent instructions for summonerswarwiki

This workspace is one Git repository. Tasks are Git branches, not separate repositories.

- Work on the branch assigned to the task by the workspace-calendar plugin. Do not switch branches or create a new repository unless the task requires it.
- Use the task's worktree as the working directory. Keep changes scoped to the workspace.
- Do not rewrite README.md or AGENTS.md unless the task requires it; the plugin generates them once.
- Keep the repository history readable: commit coherent changes with descriptive messages.
- The workspace calendar panel lists tasks and their branches; use it to open a task's conversation or VS Code worktree.

## Cloud workspace

This workspace is a 云·大肥鱼工作区 managed by the workspace-calendar plugin. The GIT map panel lists its cloud-repository status.

<!-- dsh-cloud-workspace: managed by dsh-dafeiyu-workspace -->

## Git 连接、推送与凭据

工作区界面已不再提供同步按钮，任务列表也不再有“完成任务”按钮；提交、推送、合并到 main、创建 PR/MR 等 Git 操作直接在对话中让 Agent 执行，任务本身可直接归档。

1. 先查看远端：`git remote -v`。如果远端是 GitHub：
2. 检查 SSH：`ssh -vT git@github.com`。如果输出包含 `Hi <用户名>!`（连接成功），说明这台机器本身是受信任的 SSH Git 机器，可以直接通过 SSH 执行 `git fetch`、`git push`、`git ls-remote` 等操作，无需再配置 HTTPS 凭据。
3. 如果 SSH 检测失败，或远端不是 SSH 协议：为系统 Git 配置凭据（Git Credential Manager、PAT 或 SSH 密钥），然后再手动执行 Git 操作。

注意事项：

- 插件的 GitHub token 保存在 DSH 凭据库中，不在系统 Git 凭据管理器里；插件自己推送时会把 token 作为临时 HTTP 请求头使用。
- 在 shell 中直接执行 `git push`、`git fetch`、`git ls-remote` 时使用的是系统 Git 凭据配置，可能弹出 GitHub 登录框或报错 "could not read Username"；这不代表插件 token 缺失。
- 需要插件 token 的操作（如自动审查、标记同步）仍由插件自身完成。

<!-- dsh-git-push-note -->


This file is generated once by the plugin. Edit it freely; the plugin will not overwrite an existing file.
