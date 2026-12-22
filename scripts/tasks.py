#!/usr/bin/env python3
"""Atomically claim OriginOS work across windows. Standard library only."""
import argparse
from datetime import datetime, timezone, timedelta
import json
import os
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[1]
LABELS = {"done": "已完成", "in_progress": "进行中", "ready": "待领取", "waiting": "等待依赖", "blocked": "阻塞（保留占用）", "deferred": "本期不做（保留参考）"}


def now():
    return datetime.now(timezone(timedelta(hours=8))).isoformat(timespec="seconds")


def atomic_write(path, content):
    temp = path.with_name(path.name + f".{os.getpid()}.tmp")
    try:
        temp.write_text(content, encoding="utf-8")
        os.replace(temp, path)
    finally:
        temp.unlink(missing_ok=True)


def overlap(a, b):
    a, b = a.strip("/"), b.strip("/")
    return a == b or a.startswith(b + "/") or b.startswith(a + "/")


def render(data):
    def safe(value):
        return str(value or "—").replace("|", "\\|").replace("\n", " ")
    lines = ["# OriginOS 共享 TODO", "", f"更新时间：{data['updated_at']}（北京时间）。状态真值：`docs/TASKS.json`。", "",
             "新窗口先读 `AGENTS.md` 与下方最新方向，再领取可用且不冲突的任务；deferred任务不在本期范围。", "",
             "领取：`python scripts/tasks.py claim N002 --owner W2 --note \"开始 DTB 解析\"`", "",
             "进展：`python scripts/tasks.py note N002 --owner W2 --note \"进展、接口、下一步\"`", "",
             "完成：`python scripts/tasks.py done N002 --owner W2 --note \"交接说明\" --evidence \"测试命令及结果\"`", "",
             "暂停：`release` 释放占用；`block` 保留占用并注明阻塞。不得自动接管超时任务。完整构建/运行前额外领取 V001，结束后 release。", ""]
    if data.get("direction"):
        lines += ["## 最新执行方向", "", data["direction"], "", data.get("scope_revision", ""), ""]
    for status in ("in_progress", "ready", "waiting", "blocked", "done", "deferred"):
        lines += [f"## {LABELS[status]}", "", "| ID | 任务 | 占用者 | 依赖 | 最近备注 |", "| --- | --- | --- | --- | --- |"]
        tasks = [t for t in data["tasks"] if t["status"] == status]
        for t in tasks:
            lines.append("| " + " | ".join(safe(x) for x in (t["id"], t["title"], t.get("owner"), ", ".join(t["depends"]), t.get("note"))) + " |")
        if not tasks:
            lines.append("| — | 暂无 | — | — | — |")
        lines.append("")
    lines += ["## 任务范围与验收", ""]
    for t in data["tasks"]:
        if t["status"] == "done":
            lines += [f"- **{t['id']}**：{t.get('evidence', '见状态文档')}"]
            continue
        lines += ["", f"### {t['id']} · {t['title']}", "", f"写入范围：`{'`、`'.join(t['scope'])}`。", "",
                  f"验收：{t.get('acceptance', '见任务备注')}", "", f"更新时间：{t.get('updated_at', '尚未领取')}。", ""]
    lines += ["", "## 最近交接记录", ""]
    for item in data.get("history", [])[-20:]:
        lines.append(f"- {item['at']} · {item['owner']} · {item['task']} · {item['action']}：{item['note']}")
    if not data.get("history"):
        lines.append("尚无领取记录；等待用户开启第二窗口后开始。")
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["show", "render", "claim", "note", "done", "release", "block"])
    parser.add_argument("task", nargs="?")
    parser.add_argument("--owner")
    parser.add_argument("--note")
    parser.add_argument("--evidence")
    parser.add_argument("--workspace", type=Path, default=ROOT, help=argparse.SUPPRESS)
    args = parser.parse_args()
    workspace = args.workspace.resolve()
    state, board, lock = workspace / "docs/TASKS.json", workspace / "TODO.md", workspace / ".coordination.lock"
    if args.action == "show":
        print(render(json.loads(state.read_text(encoding="utf-8"))))
        return
    if args.action != "render" and (not args.task or not args.owner or not args.note):
        parser.error("state changes require TASK --owner WINDOW --note DESCRIPTION")
    try:
        fd = os.open(lock, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except FileExistsError:
        raise ValueError("协调锁已被占用；稍后重试。不要删除仍被其他窗口使用的锁。")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as stream:
            json.dump({"pid": os.getpid(), "owner": args.owner, "at": now()}, stream)
        data = json.loads(state.read_text(encoding="utf-8"))
        by_id = {t["id"]: t for t in data["tasks"]}
        if args.action != "render":
            if args.task not in by_id:
                raise ValueError(f"unknown task: {args.task}")
            task = by_id[args.task]
            if args.action == "claim":
                if task["status"] not in ("ready", "waiting") or task.get("owner"):
                    raise ValueError(f"{args.task} 已被占用或已完成")
                pending = [d for d in task["depends"] if by_id[d]["status"] != "done"]
                if pending:
                    raise ValueError("依赖未完成：" + ", ".join(pending))
                for other in data["tasks"]:
                    if other["status"] not in ("in_progress", "blocked") or other.get("owner") == args.owner:
                        continue
                    if any(overlap(a, b) for a in task["scope"] for b in other["scope"]):
                        raise ValueError(f"写入范围与 {other['id']}（{other['owner']}）冲突")
                task.update(status="in_progress", owner=args.owner)
            else:
                if task.get("owner") != args.owner or task["status"] not in ("in_progress", "blocked"):
                    raise ValueError("只有当前占用者可更新进行中/阻塞任务")
                if args.action == "done":
                    if task.get("reusable"):
                        raise ValueError("可复用占用锁必须 release，不能 done")
                    if not args.evidence:
                        raise ValueError("done requires --evidence with actual validation results")
                    task.update(status="done", evidence=args.evidence)
                elif args.action == "release":
                    task.update(status="ready", owner=None)
                elif args.action == "block":
                    task["status"] = "blocked"
            task.update(note=args.note, updated_at=now())
            data["history"].append({"at": task["updated_at"], "owner": args.owner, "task": args.task, "action": args.action, "note": args.note})
        for task in data["tasks"]:
            if task["status"] in ("ready", "waiting"):
                task["status"] = "ready" if all(by_id[d]["status"] == "done" for d in task["depends"]) else "waiting"
        data["updated_at"] = now()
        atomic_write(state, json.dumps(data, ensure_ascii=False, indent=2) + "\n")
        atomic_write(board, render(data))
        print(f"Updated {board.name}" if args.action == "render" else f"{args.action} {args.task}: OK")
    finally:
        lock.unlink(missing_ok=True)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, KeyError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
