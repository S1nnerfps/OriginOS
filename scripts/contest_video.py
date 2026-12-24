"""Render an annotated replay of the P030 evidence (Windows, Pillow and FFmpeg)."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile

from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / "build"
MINT, WHITE, DIM, GOLD = "#72ebc6", "#f1f6fc", "#9baec2", "#ffc884"


def scenes():
    def lines(file, *prefixes):
        rows = (BUILD / file).read_text("utf8").splitlines()
        selected = []
        for prefix in prefixes:
            index = next(i for i, row in enumerate(rows) if row.startswith(prefix))
            selected.append(rows[index])
            rows = rows[index + 1:]
        return selected

    def demo(*prefixes):
        return lines("p030-demo.log", *prefixes)

    yield "预测态如何接手任务", "原生桌面", "failure", (
        "三个任务里，第二项找不到文件。", "改完文件名，系统能不能只做剩下的工作？")
    yield "从磁盘启动 Huginn", "内核启动", demo(
        "OriginOS 0.1.", "Huginn display:", "Starting disk", "OriginOS user init:"), (
        "内核主体用 Go 编写，运行在单核 RISC-V 虚拟机上。", "内核从磁盘装入第一个进程，再由它启动 Huginn。")
    yield "少打一个字母，会发生什么？", "本地语义", lines(
        "learning-probe.serial.log", "huginn> $s model teach design my little handbook",
        "Session lesson", "huginn> $h my little handbok", "Matched session", "Local suggestion",
        "Preview: read /demo/design-note", "confirm> yes"), (
        "先教系统用这句英文指代设计说明。再输入时故意少打一个 o。", "本机仍然识别出了这条指令，等我确认后才读取。")
    yield "哪一部分交给模型", "本地语义", lines(
        "learning-probe.serial.log", "huginn> $s restart session", "init: Huginn stopped",
        "huginn> $s model", "Local model off", "huginn> $s model lessons", "No session lessons."), (
        "重启会话，刚才教过的别名就消失了。本地只识别有限的意图。", "开放式请求可转交宿主的 DeepSeek 代理。这次实验全程离线。")
    yield "把三件事写进一个请求", "计划预览", demo(
        "huginn> $h plan", "Local plan steps", "step=1", "step=2", "step=3", "confirm> yes"), (
        "先列目录，同时读一份文件。两项都成功，再读发布说明。", "我故意把第二项的路径写成了一个不存在的文件。")
    yield "谁决定能开几个进程", "任务派发", demo(
        "Plan workers admitted:", "step=1", "step=2", "step=1", "action=demo.list"), (
        "内核检查页、进程槽和管道等资源。这次放行了两个工作进程。", "进程号是 3 和 4。单核上，它们轮流占用处理器。")
    yield "两次退出，只完成了一项", "失败现场", demo(
        "step=1 after=0 demo.list pages=auto complete", "step=2", "action=file.read",
        "step=3", "huginn> $s tasks", "tasks started=2"), (
        "第二项在打开文件时就失败了。第三项依赖它，所以直接跳过。", "两个进程都已结束，整个计划却只完成了三分之一。")
    yield "跳过和失败有何区别", "原生桌面", "failure", (
        "绿色表示完成，橙色表示失败，灰色表示跳过。", "这里显示的是打开桌面那一刻的计划快照。")
    yield "改一条路径，保留第一项", "恢复预览", demo(
        "huginn> $s plan fix", "Local recovery steps", "step=1", "step=2", "step=3",
        "confirm> yes", "Local recovery approved"), (
        "按 Q 回到终端，把第二项改成设计说明。", "预览里，列目录仍是完成状态。只剩下两次读取。")
    yield "发布说明什么时候能读", "恢复执行", demo(
        "Local recovery approved", "step=2", "step=2", "action=file.read",
        "step=3", "step=3", "action=file.read"), (
        "设计说明读完了，共 49 字节。第三项这才获准继续。", "发布说明读出 29 字节，整个过程没有再次列目录。")
    yield "内核只多记了一次派发", "进程计数", demo(
        "tasks started=2", "last class=4", "huginn> $s desktop", "/bin/display exited",
        "tasks started=3", "last class=3"), (
        "多出来的是中间打开的桌面。两次读取都由 Huginn 顺序完成。", "计划里有几步，和内核需要新建几个进程，是两件事。")
    yield "计算器  6 × 7", "原生桌面", "plan switch result", (
        "三项都完成了。按 Tab 切到右边的计算器，输入六乘七。", "结果是 42。两个窗口由同一个用户进程绘制。")
    yield "移动、遮挡和恢复", "原生桌面", "overlap raised minimized light", (
        "移动窗口，切换前后次序，隐藏再恢复，最后切到浅色。", "画面由客户机写入帧缓冲，浏览器只负责显示这些像素。")
    yield "一页预算够不够", "独立预算测试", lines(
        "task-probe.serial.log", "huginn> $s budget 1", "Next task", "huginn> $h list",
        "/bin/ls: task", "tasks started=0 finished=0 denied=3"), (
        "另开一次实验，把下一次派发的页预算限制为一页。", "连续试三次，内核拒绝三次，没有启动任何工作进程。")
    yield "管道写满以后，谁先走", "管道依赖检查", demo(
        "huginn> $s pipe test", "PASS pipe dependencies", "huginn> exit", "OriginOS shutdown"), (
        "父进程先读出管道数据，再等待子进程退出，给写端腾出空间。", "另外测试了空管道、满管道、其他写端和循环等待。")
    report = json.loads((ROOT / "docs/contest/verification.json").read_bytes())
    assert report["passed"] and all(row["passed"] for row in report["stages"])
    yield "预测态接管了什么", "离线验收", [
        "PowerShell   .\\origin.ps1 demo", "PowerShell   .\\origin.ps1 contest",
        f"PASS   {len(report['stages'])} / {report['total']}    docs/contest/verification.json",
        "kernel/task.go     kernel/dependencies.go", "programs/huginn_plan.h"], (
        "用户说清目标，系统安排先后次序，保留已完成的工作。", "预测态在用户态组织计划，资源限制和阻塞检查仍由内核执行。")


def render(folder, shots):
    def font(name, size):
        return ImageFont.truetype("C:/Windows/Fonts/" + name, size)

    def draw(x, y, value, face, color, width=1150):
        if canvas.textlength(value, font=face) > width:
            raise ValueError(value)
        canvas.text((x, y), value, font=face, fill=color, anchor="lm")

    frames = []
    for i, (title, section, body, subtitles) in enumerate(shots):
        images = body.split() if isinstance(body, str) else []
        for j in range(12):
            frame = Image.new("RGB", (1280, 720), "#0b131d")
            canvas = ImageDraw.Draw(frame)
            draw(56, 46, "OriginOS", font("consolab.ttf", 32), MINT)
            draw(238, 46, "RV64   /   QEMU   /   " + section, font("msyh.ttc", 20), DIM)
            draw(1080, 46, f"{i+1:02}  /  {len(shots)}", font("consola.ttf", 22), DIM)
            canvas.line((56, 80, 1224, 80), "#294153", 2)
            if images:
                name = images[j * len(images) // 12]
                snap = Image.open(BUILD / f"desktop-{name}.png")
                frame.paste(snap.resize((696, 464), Image.Resampling.NEAREST), (528, 102))
                draw(56, 170, "RAMFB   /   480 × 320", font("consola.ttf", 22), MINT)
                for k in range(0, len(title), 11):
                    draw(56, 240 + 55 * (k // 11), title[k:k+11], font("msyhbd.ttc", 39), WHITE, 468)
                draw(56, 465, "客户机画面  ·  验收截帧", font("msyh.ttc", 22), DIM)
            else:
                draw(56, 139, title, font("msyhbd.ttc", 42), WHITE)
                canvas.rounded_rectangle((56, 200, 1224, 555), 12, "#121f2f")
                draw(84, 233, "复现命令与结果" if i == len(shots)-1 else "串口记录节选",
                     font("msyh.ttc", 19), MINT)
                for k, row in enumerate(body[:min(len(body), 2 + j * 2)]):
                    color = GOLD if any(t in row for t in ("stopped", "failed", "denied=3")) else WHITE
                    draw(84, 280 + k * 40, row, font("consola.ttf", 23), color, 1110)
            draw(56, 615, subtitles[0], font("msyh.ttc", 30), WHITE)
            draw(56, 666, subtitles[1], font("msyh.ttc", 30), MINT if j >= 6 else WHITE)
            canvas.rectangle((0, 714, (i*12+j+1)*1280//(12*len(shots)), 719), MINT)
            path = folder / f"{len(frames):04}.png"
            frame.save(path)
            frames.append(path)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ffmpeg", default="ffmpeg")
    args = parser.parse_args()
    shots = list(scenes())
    with tempfile.TemporaryDirectory(dir=BUILD) as tmp:
        render(Path(tmp), shots)
        subprocess.run([args.ffmpeg, "-loglevel", "error", "-y", "-framerate", "1",
                        "-i", str(Path(tmp) / "%04d.png"), "-r", "24", "-c:v", "libx264",
                        "-preset", "veryfast", "-crf", "16", "-pix_fmt", "yuv420p",
                        "-movflags", "+faststart", str(BUILD / "OriginOS-P033.mp4")], check=True)
    script = ["# OriginOS 作品解说稿", "", "每段十二秒。画面取自离线实验的串口记录与桌面截帧，按讲解顺序剪辑。", ""]
    cues = []
    for i, (title, _, _, pair) in enumerate(shots):
        for sentence in pair:
            start = len(cues) * 6
            end = start + 6
            timing = (f"00:{start//60:02}:{start%60:02},000 --> "
                      f"00:{end//60:02}:{end%60:02},000")
            cues.append(f"{len(cues)+1}\n{timing}\n{sentence}\n")

        script.extend([f"## {i*12//60:02}:{i*12%60:02}　{title}", "", "".join(pair), ""])
    (BUILD / "OriginOS-P033.srt").write_text("\n".join(cues), encoding="utf8")
    (BUILD / "P033-script.md").write_text("\n".join(script), encoding="utf8")


if __name__ == "__main__":
    main()
