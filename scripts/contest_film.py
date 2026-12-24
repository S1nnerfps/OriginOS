"""Render the README technical film from local QEMU logs and three supplied recordings."""
import argparse
import json
import cv2
import numpy as np
import subprocess
from functools import lru_cache

from PIL import Image, ImageDraw
from launch_film import ROOT, BUILD, W, H, FPS, WHITE, MINT, CORAL, DIM, backdrop, font, ease, shot, halo

OUT = BUILD / "contest-film"
LILAC = "#b8acff"
BLUE = "#6bbfff"
MONO = "consola.ttf"
CN = "msyhbd.ttc"
REG = "msyh.ttc"
LATIN = "segoeuib.ttf"
# Start, title, on-screen commentary. Times are part of the music edit.
SCENES = [
    (0, "OriginOS", "面向人工智能与大数据计算的预测态操作系统原型"),
    (7, "只求一次导数，", "一定要先安装一个计算器吗？"),
    (14, "假如你先后用到一百种工具……", "输入、解析、绘图可以共用。每次只补上这次计算特有的逻辑。"),
    (23, "程序启动以前，系统能做什么？", "我们把这段组织计算、再根据结果调整判断的过程称为预测态。"),
    (32, "谁知道目标？谁掌握资源？", "预测态是一种逻辑工作方式。处理器沿用 RISC-V 原有的特权级。"),
    (41, "为什么愿意给预测态让出空间？", "设想让工具共用计算逻辑，让上层分担任务规划。预测态自身也占内存和处理器时间。"),
    (50, "什么时候，这笔账才划算？", "同一时刻，共享页只算一次。还要实测常驻和峰值开销，才能判断能否省下内存。"),
    (57, "有些计算，今天就能接手。", "读同一份文件，少启动一个程序。"),
    (63, "从裸机到第一条请求", "Go 编写内核，TinyGo 编译。关闭 GC 和自带调度器，由内核自己安排进程。"),
    (72, "让一个进程故意出错", "Sv39 隔离用户地址空间。子进程异常退出后，Shell 还能继续执行。"),
    (80, "切断电源，再读一次", "数据写入 VirtIO 块设备上的 OriginFS。第二次启动，文件仍能读回。"),
    (89, "能运行 Huginn，就能派发任务吗？", "内核检查启动链和映像授权。从 Shell 再启动一份 Huginn，拿不到同样的派发权。"),
    (98, "交互任务能插队几次？", "新建的交互任务可优先运行一次。两次优先选择之间，至少要有一次普通轮转。"),
    (106, "上次用了 40 页，这次估多少？", "上次峰值加 4 页余量，估算变为 44 页。两次峰值相同，硬上限仍是 64 页。"),
    (115, "把下一次的预算压到一页", "重复三次，内核拒绝三次。任务没有启动，已分配的资源回到基线。"),
    (124, "内核如何识别父子进程互等？", "内核检查等待关系，拒绝封闭循环中的阻塞。Huginn 先读管道，再等子进程。"),
    (133, "等待也有正常的时候", "256 字节的管道传完 640 字节。只要还有写端能推进，内核就允许读者等待。"),
    (141, "两个字母颠倒了，还能读到文件吗？", "本地识别给出候选，确认后才读取。系统控制命令始终留在本机。"),
    (149, "为什么先预埋 Agent？", "训练和部署本地模型受算力与时间限制。开放式请求经确认后，由宿主代理访问 DeepSeek。"),
    (157, "六次请求，四次留在本机", "每轮三个指定任务，测了两轮。少发四次请求。这里测的是端到端耗时。"),
    (165, "离线规划也有代价", "列目录再读说明，少写一条任务指令，但多了一次确认。规划和预览也需要时间。"),
    (172, "把三项工作交给系统。", "如果中途出错呢？"),
    (178, "两项先做，一项等待", "内核检查页、进程槽、管道和文件对象。这一次，两个进程在单核上交替运行。"),
    (186, "两个进程退出，只完成一项", "第二步打开文件失败，第三步随之跳过。进程退出和任务成功是两件事。"),
    (193, "路径写错了。", "已经完成的，还要重来吗？"),
    (198, "只改第二项的路径", "确认修复后，保留已完成的目录结果。两次读取依次进行。"),
    (203, "三项全部完成", "两份文件由 Huginn 顺序读出。多出来的一次派发来自中间打开的桌面。"),
    (210, "一个进程，两个窗口", "客户机绘制计划快照和计算器，写入 RAMFB。浏览器只展示这块帧缓冲。"),
    (217, "复现这组内核实验", "安装工具链后即可离线验收。独立演示盘不会覆盖原来的用户磁盘。"),
    (224, "OriginOS", "你决定做什么，系统安排先后。"),
]
END = 230
CHAPTERS = [(0, "设计动机"), (32, "资源与权限"), (63, "内核基础"), (89, "任务派发"),
            (124, "管道与阻塞"), (141, "本地与在线"), (172, "故障恢复"), (210, "桌面与验收")]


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
    if a in (0, 224):
        img = Image.fromarray(cv2.add(np.asarray(backdrop(False)),np.asarray(halo(t))))
    else:
        img = backdrop(a in (72, 115, 124, 186, 193)).copy()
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

    if a in (0,224):
        mid(487,"OriginOS",151,WHITE,.08,LATIN)
        mid(640,"面向人工智能与大数据计算" if a == 0 else "Go    /    RISC-V    /    Huginn",39,MINT,.62,REG)
        if a == 0:
            d.rectangle((0,952,1920,1080),"#050b14")
            mid(1008,"预测态操作系统原型    /    华东区域赛  ·  操作系统原理",33,DIM,.6,REG)
        else:
            d.rectangle((0,970,1920,1080),"#050b14")
            mid(1020,caption,37,MINT,.4)
    elif a in (7,57,172,193):
        mid(444,title,100)
        mid(603,caption,89,CORAL if a == 193 else MINT,.72)
        if a==57:
            mid(792,"Shell   →   /bin/cat      ·      Huginn   →   read()",42,DIM,1.6,REG)
    else:
        chapter = max(k for k,c in enumerate(CHAPTERS) if t>=c[0])
        label(110,78,"OriginOS",42,WHITE,0,LATIN)
        mono(335,82,f"/  {chapter+1:02}",30,DIM)
        label(470,80,CHAPTERS[chapter][1],31,DIM,0,REG)
        mono(1420,80,"RV64   /   QEMU VIRT",30,DIM)
        d.line((110,139,1810,139),"#304558",2)
        d.line((110,139,110+1700*t/END,139),MINT,4)
        if a not in (186,203,210):
            label(110,252,title,73)
        mid(967,caption,40,MINT,.55,REG)
        if a in RECORDS:
            source = {63:BOOT,72:BOOT,80:"kernel-accept-{0,1}.log",89:TASK,115:TASK,
                      133:"kernel-accept-0.log + p030-demo.log",141:"semantic-probe.serial.log"}[a]
            panel(354,855)
            mono(166,409,"UART   /   "+source,30,DIM,.25)
            for k,row in enumerate(RECORDS[a]):
                col = CORAL if any(x in row for x in ("FAULT","unavailable","denied","-15")) else WHITE
                if row.startswith(("PASS","STREAM","Preview","survived","gamma","OriginOS user")):
                    col = MINT
                mono(167,502+k*70,row,36,col,.55+k*.62)
            if a in (80,89,115,133,141):
                tag = {80:"两次启动",89:"SYS_TASK_FORK   /   25",115:"连续三轮",
                       133:"管道容量   256 B",141:"输入误拼   desgin"}[a]
                label(1740,408,tag,32,LILAC,.4,REG,"rm")
        elif a == 14:
            for j,word in enumerate(["计算器","绘图工具","单位转换"]):
                x = 390+570*j
                label(x,428,word,56,WHITE,.3+j*.32,CN,"mm")
                path([(x,514),(x,580),(960,680)],1+j*.25)
            mid(769,"表达式解释    /    数据处理    /    图形绘制",53,MINT,1.8)
        elif a == 23:
            for j,(name,value) in enumerate([("意图","用户到底要什么"),("执行","哪些步骤可以同时做"),("资源","还剩多少页可用")]):
                x = 361+600*j
                label(x,496,name,83,[BLUE,MINT,LILAC][j],.42+j*.72,CN,"mm")
                label(x,650,value,41,WHITE,.65+j*.72,REG,"mm")
                if j:
                    path([(x-380,502),(x-230,502)],j*.6)
            mid(803,"输入请求     →     形成计划     →     检查预算     →     记录结果",34,DIM,2.4,REG)
        elif a == 32:
            for j,(name,value) in enumerate([("U-mode  /  Huginn","理解意图，组织步骤，保留结果"),
                                              ("系统调用  25","申请派发任务"),
                                              ("S-mode  /  内核","验证权限，分配内存，调度进程")]):
                y = 439+j*159
                label(141,y,name,48,[MINT,DIM,BLUE][j],.38+j*.64)
                label(850,y,value,45,WHITE,.53+j*.64,REG)
            path([(714,430),(714,749)],.45,2.4)
        elif a == 41:
            label(116,378,"资源分配设想  ·  面积不代表实测比例",34,DIM,.3,REG)
            share = ease((s-1)/2.4)
            for x1,x2,color,word in [(120,801-share*200,BLUE,"内核"),(801-share*200,801+share*320,MINT,"预测态"),
                                     (801+share*320,1800,LILAC,"应用")]:
                if x2-x1 > 20:
                    d.rounded_rectangle((x1,470,x2-9,652),18,color)
                    if x2-x1>225:
                        label((x1+x2)/2,557,word,54,"#081423",.12,CN,"mm")
            mid(782,"保护与分配                 共享的规划和计算                 专用逻辑与数据",39,WHITE,2.3,REG)
        elif a == 50:
            mid(490,"预测态开销   <   内核和应用合计减少的开销",66,MINT,.48)
            mid(662,"独立应用     /     共享解释器     /     预测态组织计算",46,WHITE,1.15,REG)
            mid(800,"待验证的内存假设",36,CORAL,1.9)
        elif a == 98:
            names = ["轮转","优先","轮转","优先","轮转"]
            for k,name in enumerate(names):
                x = 274+k*342
                on = k==min(4,int(s/1.21))
                if k:
                    d.line((x-230,547,x-113,547),"#345367",3)
                d.ellipse((x-112,435,x+112,659),"#103739" if on else "#0d1926",MINT if on else "#395568",4)
                label(x,547,name,47,MINT if name=="优先" else WHITE,.28*k,CN,"mm")
            mid(795,"调度示意   /   优先选择不推进普通轮转游标",39,DIM,1,REG)
        elif a == 106:
            bars(455,["首次成功派发","再次派发"],[64,44],["64","44"]," pages",64,
                 "准入估算    /    同类映像峰值 40 页    /    估算时加 4 页余量")
        elif a == 124:
            label(327,575,"父进程",70,WHITE,.4,CN,"mm")
            label(1593,575,"子进程",70,WHITE,.6,CN,"mm")
            path([(525,501),(1395,501)],1,2.6,CORAL)
            path([(1395,657),(525,657)],1,2.6,CORAL)
            mid(431,"wait    等子进程退出  →",42,CORAL,.7,REG)
            mid(743,"←  管道已满，等父进程读取",42,CORAL,1.2,REG)
            mid(835,"先读数据，再 wait",40,MINT,3.1)
        elif a == 149:
            for k,(head,sub,foot) in enumerate([("$h","本地优先","已知意图与会话别名"),("$o","在线生成","宿主代理访问模型"),("$s","系统控制","断网可用")]):
                x = 370+595*k
                label(x,475,head,102,[MINT,LILAC,BLUE][k],.3+.5*k,MONO,"mm")
                label(x,618,sub,54,WHITE,.55+.5*k,CN,"mm")
                label(x,737,foot,38,DIM,.8+.5*k,REG,"mm")
            mid(841,"$h 需要模型时，与 $o 共用在线出口",31,DIM,2,REG)
        elif a == 157:
            st = BENCH["online_summary"]
            times = [st[x]["mean_round_ms"] for x in ("remote","hybrid")]
            bars(465,["全部在线","本地优先"],times,[f"{x:.2f}" for x in times]," ms",1450,
                 "每轮总耗时均值    /    API 调用合计  6 → 2    /    两组均正确完成 6 项")
        elif a == 165:
            data = BENCH["offline_summary"]
            times = [data[x]["median_ms"] for x in ("shell","chain")]
            bars(465,["Shell","本地多步计划"],times,[f"{x:.2f}" for x in times]," ms",21,
                 "每组 20 次的中位耗时    /    脚本自动确认    /    不计人工思考时间")
        elif a == 178:
            mono(112,384,PLAN[0],35,WHITE,.45)
            for j,word in enumerate(["列目录","读文件"]):
                y = 565+j*176
                mono(145,y,f"PID  {3+j}",38,BLUE,.77+j*.33)
                label(400,y,word,50,WHITE,1+j*.33)
                path([(653,y),(925,y),(1082,653),(1310,653)],1.4,2.7)
            label(1360,652,"读发布说明",57,MINT,1.5)
            mono(145,849,PLAN[1],34,DIM,2.4)
        elif a in (186,203,210):
            if a == 210:
                keys = ["plan","switch","result","overlap","raised","minimized","clamped","light"]
                k = sum(s>=sec for sec in (.6,1.25,2.6,3.45,4.3,5.1,5.9))
                key = keys[k]
                note = ["PLAN","TAB","6 × 7 = 42","MOVE","FOCUS","HIDE","RESTORE","LIGHT"][k]
                sub = "桌面与计算器"
            elif a == 186:
                key,note,sub = "failure","stage=open   bytes=0","完成了 1 / 3"
            else:
                key,note,sub = "plan","started   2  →  3","完成了 3 / 3"
            y = int(205+41*(1-ease(s/.65)))
            d.rounded_rectangle((811,y-11,1793,y+651),19,"#192c3b","#4b6277",2)
            img.paste(shot(key),(822,y))
            mono(829,894,"QEMU   /   RAMFB   480 × 320   /   2×",24,DIM,.35)
            label(110,355,title,52,WHITE,0,CN,width=690)
            label(110,516,sub,67,CORAL if a==186 else MINT,.5)
            label(111,671,note,41,DIM,1,REG)
        elif a == 198:
            mono(110,436,PLAN[2],57,MINT,.32)
            for j,word in enumerate(["列目录   保留","设计说明   重试","发布说明   继续"]):
                label(119+j*573,654,word,49,WHITE,.6+.4*j)
            mono(110,813,"confirm> yes",37,BLUE,1.8)
        elif a == 217:
            mono(115,442,r".\origin.ps1 demo",61,WHITE,.35)
            mono(115,599,r".\origin.ps1 contest",61,WHITE,.95)
            label(117,772,"12 / 12  组离线检查通过",46,MINT,1.6)
            mono(1020,776,"docs/contest/verification.json",36,DIM,2)
    fade = min(1,.25+s*5,remain/(.8 if a==224 else .18))
    if fade<1:
        img = Image.blend(Image.new("RGB",img.size,"#03060a"),img,fade)
    return img


def timestamp(t):
    return f"00:{t//60:02}:{t%60:02}"


def write_text():
    cues, doc = [], ["# OriginOS 参赛视频文字稿", "", "全片 3 分 50 秒。采用屏幕文字和配乐，串口记录与桌面截帧来自多次独立实验。图示用于解释原理，资源分区没有按实际大小绘制。", ""]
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
    ap.add_argument("--tracks",nargs=3)
    args = ap.parse_args()
    OUT.mkdir(exist_ok=True,parents=True)
    write_text()
    if args.preview:
        sheet = Image.new("RGB",(1600,1800))
        for k,(t,_,_) in enumerate(SCENES):
            end = SCENES[k+1][0] if k+1<len(SCENES) else END
            sheet.paste(draw_frame(end-1).resize((400,225)),(k%4*400,k//4*225))
        sheet.save(OUT/"review.jpg",quality=94)
        return
    if not args.tracks:
        ap.error("supply two 86s recordings and the 60s launch track")
    # Edit only recorded audio. Bring back the opening theme before the final demo.
    mix = ("[1:a]asplit=2[b][r];[b]atrim=end=82[b1];[2:a]atrim=end=60,volume=2dB[b2];"
           "[r]atrim=start=48:end=82,asetpts=PTS-STARTPTS[b3];"
           "[b1][b2]acrossfade=d=2[c];[c][b3]acrossfade=d=2[e];"
           "[e][3:a]acrossfade=d=2,afade=t=out:st=228:d=2[m]")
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
