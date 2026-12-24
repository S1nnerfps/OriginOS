"""Render the README technical film from local QEMU logs and two supplied recordings."""
import argparse
import json
import cv2
import numpy as np
import subprocess
from functools import lru_cache

from PIL import Image, ImageDraw
from launch_film import ROOT, BUILD, W, H, FPS, WHITE, MINT, CORAL, DIM, backdrop, font, ease, shot, halo

OUT = BUILD / "prediction"
LILAC = "#b8acff"
BLUE = "#6bbfff"
MONO = "consola.ttf"
CN = "msyhbd.ttc"
REG = "msyh.ttc"
LATIN = "segoeuib.ttf"
# Start, title, on-screen commentary. Times are part of the music edit.
SCENES = [
    (0,"OriginOS","面向人工智能与大数据计算的预测态操作系统原型"),
    (5,"程序还没有启动，","操作系统能提前做多少判断？"),
    (11,"Huginn 的预测模型，原计划在本机运行","我们希望在设备上预埋一个小模型，让它直接参与计算规划。"),
    (19,"现在，先用 DeepSeek 验证这条路","时间和算力不足以训练本地模型。现阶段预埋 Agent，调用 DeepSeek API 验证方案。"),
    (28,"模型给出建议，谁决定能否执行？","模型提出建议。Huginn 校验计划并等待确认，内核决定能否派发。"),
    (36,"为什么把它叫作预测态？","在创建进程前先判断意图、步骤和开销，执行结果又能修正下一次判断。"),
    (44,"为预测态让出资源，值得吗？","设想让应用共用工具逻辑，让上层分担内核的任务策略。共享工作区也需要内存。"),
    (52,"接管一次读取，能省下什么？","读同一份文件，Huginn 省了一次程序启动。整个系统能省多少内存，仍需测量。"),
    (60,"断开网络，内核照常启动","Go 内核由 TinyGo 编译。Huginn 运行在用户态，预测态沿用现有特权级。"),
    (67,"同一份程序，为什么被拒绝？","内核核对启动链和映像。通过 Shell 再启动的 Huginn 没有专用派发权。"),
    (74,"任务上次用了 40 页","内核按历史峰值加 4 页估算。两次峰值都是 40 页，硬上限仍是 64 页。"),
    (81,"资源不够，内核会放行吗？","即使计划获准，创建和装入程序时仍要检查页上限。每次只给一页，三次都被拒绝。"),
    (88,"如何避免父子进程互等？","Huginn 先读管道，再等子进程。内核跟踪等待关系，拒绝会形成封闭等待的阻塞。"),
    (96,"规划要付出多少时间？","列目录再读说明，用户少写一条任务指令，多一次确认。脚本自动确认，计时包含预览。"),
    (103,"六次请求，只需两次联网","两轮指定任务中，四次由本地识别直接处理。耗时包含网络等待。"),
    (110,"如果每天都要分析一批新日志","设想只说一次目标，系统按数据依赖安排读取、筛选和汇总。"),
    (117,"哪些工作值得重新计算？","若一份输入更新，只重算受影响的分支。当前原型已能在修正路径后保留成功步骤。"),
    (124,"把推理留在本地，会改变什么？","目标是在断网时也能规划复杂任务。下一步要测模型常驻开销和端到端耗时。"),
    (131,"今天就能复现的部分","在单核 QEMU 上复查任务派发、管道依赖和失败恢复，无需 API 密钥。"),
    (136,"OriginOS","在进程创建之前，就开始安排计算。"),
]
END = 140
CHAPTERS = [(0,"本地模型与原型"),(36,"设计取舍"),(60,"内核实测"),(96,"性能对照"),(110,"下一步"),(131,"复现")]
@lru_cache(None)
def log(name):
    return (BUILD / name).read_text("utf8").splitlines()


def rows(name, *keys):
    data = log(name)
    result = []
    for key in keys:
        i = next(k for k, row in enumerate(data) if row.startswith(key))
        result.append(data[i])
        data = data[i+1:]
    return result


BOOT = "kernel-accept-0.log"
TASK = "task-probe.serial.log"
DEMO = "p030-demo.log"
RECORDS = {
    63: rows(BOOT, "M-mode", "Sv39 enabled", "Storage: OriginFS", "Starting disk", "OriginOS user init"),
    72: rows(BOOT, "origin$ fault", "USER FAULT pid=", "sh: child 34", "origin$ echo survived", "survived"),
    80: rows(BOOT, "origin$ write /home/note", "origin$ append /home/note")
        + rows("kernel-accept-1.log", "origin$ cat /home/note", "alpha beta", "gamma"),
    89: rows(TASK, "origin$ /bin/huginn", "huginn> $h list demo", "/bin/ls: task fork unavailable"),
    115: rows(TASK, "huginn> $s budget 1", "Next task", "huginn> $h list", "/bin/ls: task resource",
              "tasks started=0 finished=0 denied=3"),
    133: rows(BOOT, "origin$ gen | check", "STREAM640 OK") + rows(DEMO, "huginn> $s pipe test", "PASS pipe dependencies"),
    141: rows("semantic-probe.serial.log", "huginn> $h FIND the desgin", "Local suggestion", "Preview: read", "Type yes", "confirm> yes"),
}
BENCH = json.loads((ROOT / "docs/plan-benchmark.json").read_bytes())
REPORT = json.loads((ROOT / "docs/contest/verification.json").read_bytes())
PLAN = rows(DEMO, "huginn> $h plan list", "Plan workers admitted", "huginn> $s plan fix")
assert "3 4" in PLAN[1] and "design-note" in PLAN[2]
assert REPORT["passed"] and REPORT["total"] == 12
assert rows(TASK, "last class=1 limit=64 estimate=64 peak_pages=40",
            "last class=1 limit=64 estimate=44 peak_pages=40")
assert rows(DEMO, "tasks started=2 finished=2", "action=file.read outcome=complete stage=done bytes=49",
            "action=file.read outcome=complete stage=done bytes=29", "tasks started=3 finished=3")


def draw_frame(t):
    i = max(k for k, row in enumerate(SCENES) if row[0] <= t)
    a, title, caption = SCENES[i]
    s = t-a
    remain = (SCENES[i+1][0] if i+1 < len(SCENES) else END)-t
    if a in (0, 136):
        img = Image.fromarray(cv2.add(np.asarray(backdrop(False)),np.asarray(halo(t))))
    else:
        img = backdrop(a in (67, 81, 88)).copy()
    d = ImageDraw.Draw(img)

    def label(x, y, value, size, color=WHITE, delay=0, face=CN, align="lm", width=1720):
        v = ease((s-delay)/.58)
        if v <= 0:
            return
        f = font(size, face)
        w = d.textlength(value, font=f)
        if w > width or (align == "lm" and w+x>W-26):
            raise ValueError((a,value,w,width))
        ink = tuple(int(int(color[k:k+2],16)*v) for k in (1,3,5))
        d.text((x,y+25*(1-v)),value,fill=ink,font=f,anchor=align)

    def mid(y,value,size,color=WHITE,delay=0,face=CN):
        label(960,y,value,size,color,delay,face,"mm")

    def mono(x,y,value,size=34,color=MINT,delay=0):
        label(x,y,value,size,color,delay,MONO)

    def path(points, delay=0, duration=1.8, color=MINT):
        d.line(points, "#365465", 5)
        if s <= delay:
            return
        z = ((s-delay)/duration % 1)*(len(points)-1)
        k = int(z)
        x,y = [points[k][j]+(points[k+1][j]-points[k][j])*(z-k) for j in (0,1)]
        d.ellipse((x-10,y-10,x+10,y+10),color)

    def panel(y,b):
        d.rounded_rectangle((112,y,1808,b),22,"#0a1521","#294050",2)

    def bars(top, names, vals, last, unit, maximum, detail):
        for j,(name,v) in enumerate(zip(names, vals)):
            y = top+j*175
            label(120,y,name,44,WHITE,.25+j*.3)
            x = 550
            d.rounded_rectangle((x,y-18,x+710,y+18),16,"#20374b")
            length = 710*v/maximum*ease((s-.45-j*.6)/1.25)
            col = [BLUE,MINT][j]
            if length > 4:
                d.rounded_rectangle((x,y-18,x+length,y+18),min(16,int(length/2)),col)
            mono(1320,y,last[j]+unit,51,col,.7+j*.6)
        label(121,788,detail,35,DIM,2.05,REG)

    if a in (0,136):
        mid(487,"OriginOS",151,WHITE,.08,LATIN)
        mid(640,"面向人工智能与大数据计算" if a == 0 else "Go    /    RISC-V    /    Huginn",39,MINT,.62,REG)
        if a == 0:
            d.rectangle((0,952,1920,1080),"#050b14")
            mid(1008,"预测态操作系统原型    /    华东区域赛  ·  操作系统原理",33,DIM,.6,REG)
        else:
            d.rectangle((0,970,1920,1080),"#050b14")
            mid(1020,caption,37,MINT,.4)
    elif a==5:
        mid(445,title,95)
        mid(610,caption,88,MINT,.62)
    else:
        chapter = max(k for k,c in enumerate(CHAPTERS) if t>=c[0])
        label(110,78,"OriginOS",42,WHITE,0,LATIN)
        mono(335,82,f"/  {chapter+1:02}",30,DIM)
        label(470,80,CHAPTERS[chapter][1],31,DIM,0,REG)
        mono(1420,80,"RV64   /   QEMU VIRT",30,DIM)
        d.line((110,139,1810,139),"#304558",2)
        d.line((110,139,110+1700*t/END,139),MINT,4)
        label(110,252,title,70)
        mid(966,caption,36,MINT,.42,REG)

        def flow(words,notes,accent=MINT):
            for j,(word,note) in enumerate(zip(words,notes)):
                x = 350+610*j
                label(x,518,word,58,accent if j==1 else WHITE,.2+j*.48,CN,"mm",520)
                label(x,656,note,35,DIM,.55+j*.48,REG,"mm",554)
                if j:
                    path([(x-400,516),(x-218,516)],.4*j,1.45,accent)

        def pair(y,key,value,delay,color=MINT):
            label(130,y,key,48,color,delay)
            label(670,y,value,46,WHITE,delay+.28,REG,width=1140)

        def foot(value):
            mid(825,value,34,DIM,1.75,REG)

        if a in (11,19):
            goal = a==11
            mid(375,"设计目标    /    设备内完成推理" if goal else "当前原型    /    按需请求远端模型",38,BLUE,.12)
            flow(["用户请求","本地小模型" if goal else "预埋 Agent","执行计划"],
                 ["交给 Huginn","在本机推断意图" if goal else "宿主代理调用 DeepSeek","交给内核检查"],MINT if goal else LILAC)
            mid(808,"目标是断网也能规划复杂任务" if goal else "当前验证规划与执行的配合，尚未部署本地模型权重",39,MINT if goal else LILAC,1.6,REG)
        elif a==28:
            pair(440,"客户机    Huginn","已知意图本地处理，复杂请求可转交宿主",.24)
            pair(592,"宿主机    代理","经授权调用 DeepSeek API，取回候选操作",.84,LILAC)
            pair(744,"内核       RV64","核验派发权限、页预算和可用资源",1.38,BLUE)
            foot("$s 系统控制始终在本机执行")
        elif a==36:
            flow(["意图","执行","资源"],["用户要完成什么","哪些步骤能一起做","需要多少页和管道"])
            foot("预测态是逻辑工作方式，处理器没有新增特权级")
        elif a==44:
            mid(377,"资源分配设想  ·  面积不代表实测值",33,DIM,.22,REG)
            share=ease((s-.7)/2.2)
            for x1,x2,col,name in [(120,810-share*217,BLUE,"内核"),(810-share*217,810+share*380,MINT,"预测态"),(810+share*380,1800,LILAC,"应用")]:
                if x2-x1>20:
                    d.rounded_rectangle((x1,462,x2-8,620),20,col)
                    if x2-x1>238:
                        label((x1+x2)/2,540,name,56,"#0c1724",.1,CN,"mm")
            mid(743,"要省内存，预测态开销必须小于内核与应用合计减少的开销。",46,WHITE,1.7,REG)
        elif a==52:
            pair(464,"Shell","启动 /bin/cat，子进程读文件",.4,BLUE)
            pair(623,"Huginn","在当前进程内直接 read",1)
            foot("同一份 /demo/release-note    ·    早期版本实测    ·    docs/experiments")
        elif a in (60,67,81):
            source,events = {
                60:("kernel-accept-0.log",RECORDS[63]),
                67:("task-probe.serial.log",RECORDS[89]),
                81:("task-probe.serial.log",RECORDS[115])}[a]
            panel(344,852)
            mono(167,407,"UART   /   "+source,31,DIM,.22)
            for k,row in enumerate(events):
                color=CORAL if "denied" in row or "unavailable" in row else WHITE
                mono(167,503+70*k,row,36,color,.45+.44*k)
            if a==67:
                label(167,776,"PID 1 启动的 Huginn 才能申请 SYS_TASK_FORK",38,MINT,2,REG)
        elif a==74:
            bars(460,["首次准入估算","再次准入估算"],[64,44],["64","44"]," pages",64,"任务派发记录    /    同类映像峰值 40 页    /    估算值不等于实际分配量")
        elif a==88:
            for x,word in [(328,"父进程"),(1592,"子进程")]:
                label(x,554,word,67,WHITE,.33,CN,"mm")
            path([(510,476),(1408,476)],.85,2,CORAL)
            path([(1408,620),(510,620)],.85,2,CORAL)
            mid(404,"等待子进程退出  →",43,CORAL,.48)
            mid(699,"←  管道已满，等待父进程读取",43,CORAL,1)
            mid(826,"实测    /    容量 256 字节的管道传完 640 字节    /    STREAM640 OK",36,MINT,2.12,REG)
        elif a in (96,103):
            online=a==103
            data=BENCH["online_summary" if online else "offline_summary"]
            vals=[data[x]["mean_round_ms" if online else "median_ms"] for x in (["remote","hybrid"] if online else ["shell","chain"])]
            bars(451,["全部在线","本地优先"] if online else ["Shell","本地多步计划"],vals,
                 [f"{v:.2f}" for v in vals]," ms",1450 if online else 21,
                 "每轮三项任务的平均总耗时    /    API 调用合计 6 → 2    /    两组均完成 6 项" if online else "本地两步任务    /    每组 20 次的中位数    /    不含人工思考时间")
        elif a==110:
            mid(398,"应用设想    /    尚未实现批量日志分析",34,LILAC,.35,REG)
            mid(566,"“找出今天最慢的请求，和昨天比一比。”",68,WHITE,.6)
            mid(749,"读取分片     →     筛选慢请求     →     对比两天的结果",43,MINT,1.45,REG)
        elif a==117:
            for j,(name,word) in enumerate([("昨天的日志","复用结果"),("今天的日志","更新后重算")]):
                y=448+208*j
                label(129,y,name,48,WHITE,.2+j*.42)
                label(520,y,word,48,[MINT,CORAL][j],.66+j*.5)
                path([(868,y),(1040,y),(1170,552),(1300,552)],.75,1.6,[MINT,CORAL][j])
            label(1360,551,"重新汇总",57,MINT,1)
            foot("未来设想    /    追踪输入变化及其影响范围")
        elif a==124:
            pair(440,"本地推理","减少外发请求，把敏感数据留在设备上",.2)
            pair(594,"资源感知","根据空闲页和数据量调整并发规模",.82,BLUE)
            pair(750,"云端协同","本地能力不足时，经授权再委托远端",1.45,LILAC)
            foot("研究方向    /    设备端模型与跨设备计算尚待验证")
        elif a==131:
            # Keep the evidence above the footer.
            img.paste(shot("result").resize((780,520)),(923,360))
            mono(120,470,r".\origin.ps1 demo",50,WHITE,.25)
            mono(120,606,r".\origin.ps1 contest",50,WHITE,.6)
            label(120,768,"12 / 12  组离线检查通过",45,MINT,1)
    fade = min(1,.25+s*5,remain/(.8 if a==136 else .18))
    if fade<1:
        img = Image.blend(Image.new("RGB",img.size,"#03060a"),img,fade)
    return img


def timestamp(t):
    return f"00:{t//60:02}:{t%60:02}"


def write_text():
    cues, doc = [], ["# OriginOS 参赛视频文字稿", "", "全片 2 分 20 秒。采用屏幕文字和配乐，串口记录与桌面截帧来自多次独立实验。图示用于解释原理，资源分区没有按实际大小绘制。", ""]
    for i,(start,title,line) in enumerate(SCENES):
        stop = SCENES[i+1][0] if i+1<len(SCENES) else END
        cues.append(f"{i+1}\n{timestamp(start)},000 --> {timestamp(stop)},000\n{title}\n{line}\n")
        doc.extend([f"## {timestamp(start)[3:]}　{title}","",line,""])
    (OUT/"OriginOS.srt").write_text("\n".join(cues),encoding="utf8")
    (OUT/"script.md").write_text("\n".join(doc),encoding="utf8")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--preview",action="store_true")
    ap.add_argument("--ffmpeg",default="ffmpeg")
    ap.add_argument("--tracks",nargs=2)
    args = ap.parse_args()
    OUT.mkdir(exist_ok=True,parents=True)
    write_text()
    if args.preview:
        sheet = Image.new("RGB",(1600,1125))
        for k,(t,_,_) in enumerate(SCENES):
            end = SCENES[k+1][0] if k+1<len(SCENES) else END
            sheet.paste(draw_frame(end-1).resize((400,225)),(k%4*400,k//4*225))
        sheet.save(OUT/"review.jpg",quality=94)
        return
    if not args.tracks:
        ap.error("supply one 86s recording and the 60s launch track")
    # Edit only recorded audio. Bring back the opening theme before the final demo.
    mix = "[1:a]atrim=end=82[b];[b][2:a]acrossfade=d=2,afade=t=out:st=139:d=1[m]"
    cmd = [args.ffmpeg,"-v","error","-y","-f","rawvideo","-pix_fmt","rgb24",
           "-s","1920x1080","-r",str(FPS),"-i","-"]
    for track in args.tracks:
        cmd.extend(["-i",track])
    cmd.extend(["-filter_complex",mix,"-map","0:v","-map","[m]","-c:v","libx264",
                "-threads","6","-crf","16","-preset","veryfast","-pix_fmt","yuv420p",
                "-c:a","aac","-b:a","256k","-movflags","+faststart","-t",str(END),
                str(OUT/"OriginOS.mp4")])
    with subprocess.Popen(cmd,stdin=subprocess.PIPE) as p:
        for i in range(FPS*END):
            if i%(FPS*20)==0:
                print(i//FPS,flush=True)
            p.stdin.write(draw_frame(i/FPS).tobytes())
        p.stdin.close()
        if p.wait():
            raise SystemExit("Encoding failed")


if __name__ == "__main__":
    main()
