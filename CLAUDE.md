# cc-connect Product Development Instructions

## Primary product goal

让终端和微信成为同一个 daemon-owned Claude Code / Codex session
的两个前端，支持：

- ccw start
- ccw attach
- 全局项目与会话切换
- 微信实时查看终端运行
- 微信向当前会话发送消息
- 微信 approve / deny 真实 permission request

只有真实终端与微信端到端链路通过，项目才算完成。

## Authoritative documents

开始任何工作前必须阅读：

1. D:\AI\handoff\cc-connect-product\00_IMPLEMENTATION_PLAN_V3.0.md
2. D:\AI\handoff\cc-connect-product\01_PROJECT_STATE.md
3. 当前 worktree 根目录下的 TASK.md

Word 归档版本：

D:\AI\handoff\cc-connect-product\00_IMPLEMENTATION_PLAN_V3.0.docx

Markdown 计划是代理执行时的权威版本。

## Existing completed foundation

以下内容已经存在，不得重新设计或重做：

- Identity mapping
- Session catalog adapter foundation
- Session event hub
- Minimal turn events
- Agent text/tool events
- Permission event model
- Permission registry
- Permission coordinator
- Engine permission adapters
- Permission shadow integration
- Read-only Session Gateway foundation
- Parent helper process isolation
- Process outcome observation
- Permission capture timeout
- Unexpected event sequence classification
- Nine-class protocol matrix
- R6A test harness

Relevant commits:

- e70f617ddfbbf25878fecdb086130ba487bc0246
- 3c435c2

开始实现前应检查相关源码和 git history，但不得重新开始协议审计。

## Current missing product functions

- daemon-owned SessionSupervisor
- Gateway write API
- ccw start/list/attach/send/stop/resume
- global ProjectCatalog and SessionCatalog
- WeChat live session attachment
- WeChat real permission approve/deny
- terminal + WeChat end-to-end acceptance

## Execution policy

持续工作直到 TASK.md 的验收标准全部满足，或遇到硬阻断。

普通设计和实现决策自行完成，不询问用户。

允许：

- 修改当前 cc-connect worktree 中的代码
- 新增文件和依赖
- 编译
- 运行针对性测试
- 创建 checkpoint commit
- 启动和停止明确属于本任务的测试进程

禁止：

- 删除或覆盖当前 worktree 以外的文件
- 删除用户其他项目
- git clean
- git reset --hard
- 批量结束归属不明的进程
- 打印 token、认证值或 .env 内容
- push
- 因 UI、命名、文档或非关键测试问题暂停产品主线

## Goal drift rule

每个准备执行的新工作必须回答：

这项工作是否直接推进以下至少一项？

- ccw attach
- daemon-owned session
- 微信实时会话
- 微信消息发送
- 微信 permission approval

若答案是否，则不进入当前开发任务。

## Checkpoints

每完成一个可独立验证的阶段就创建 checkpoint commit。

失败时保留已有成果，并在 LATEST_ERROR.md 中记录：

- 当前阶段
- 失败命令
- 错误摘要
- 已尝试修复
- 当前 commit
- 推荐继续方式

## Completion report

完成后生成 FINAL_REPORT.md，并报告：

TASK_COMPLETE=true/false
THIS_TASK_MOVED_PRIMARY_GOAL_FORWARD=true/false
USER_VISIBLE_FUNCTION_ADDED=
TESTS_PASSED=true/false
FINAL_COMMIT=
WORKTREE_CLEAN=true/false
HARD_BLOCKER=
NEXT_PRODUCT_BLOCKER=
MANUAL_ACCEPTANCE_STEPS=