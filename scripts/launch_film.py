"""Render the 60 s OriginOS release film using a supplied soundtrack and QEMU evidence."""
import argparse
from functools import lru_cache
from pathlib import Path
import subprocess
import math

import cv2
import numpy as np
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / "build"
OUT = BUILD / "launch"
W, H, FPS = 1920, 1080, 24
MINT, WHITE, DIM, CORAL = "#80f5d4", "#f2f6ff", "#a0b4cd", "#ff987b"
cv2.setNumThreads(2)


def ease(x):
    return 1 - (1 - min(1, max(0, x))) ** 3


@lru_cache(None)
def font(size, family):
    return ImageFont.truetype("C:/Windows/Fonts/" + family, size)


@lru_cache(None)
def backdrop(warm):
    y, x = np.mgrid[-1:1:270j, -1:1:480j]
    pixels = np.zeros((*x.shape, 3)) + [4, 8, 16]
    for cx, cy, color, spread in [
            (0.7, -.15, [61, 21, 18] if warm else [8, 51, 68], .59),
            (-.8, 1.3, [28, 35, 81], .75), (.2, -1.3, [22, 18, 50], .66)]:
        pixels += np.exp(-((x-cx)**2+(y-cy)**2)/spread)[..., None] * color
    return Image.fromarray(cv2.resize(pixels.astype('uint8'), (W, H)))


def halo(t):
    art = np.zeros((H, W, 3), dtype='uint8')
    theta = np.linspace(0, math.tau, 460)
    for i in range(68):
        k = i/68
        angle = theta + t*.22
        r = 400 + 80*k + (48+64*k)*np.sin(3*angle+5*k+t*.44)
        x = 960 + r*np.cos(theta)*1.23
        y = 540 + r*np.sin(theta)*.84 + 85*np.sin(2*angle+4*k)
        color = (int(28+38*k), int(80+120*k), int(216-42*k))
        cv2.polylines(art, [np.column_stack((x,y)).astype(np.int32)], True, color, 1, cv2.LINE_AA)
    glow = cv2.GaussianBlur(cv2.resize(art, (480,270)), (25,25), 7)
    return Image.fromarray(cv2.addWeighted(art, .85, cv2.resize(glow, (W,H)), 1.1, 0))


@lru_cache(None)
def shot(key):
    src = Image.open(BUILD / f"desktop-{key}.png").convert("RGB")
    return src.resize((960,640), Image.Resampling.NEAREST)


def frame(t):
    cuts = [0, 4, 8, 14, 22, 28, 32, 38, 44, 50, 54, 60]
    n = next(i for i, end in enumerate(cuts[1:]) if t < end)
    s, left = t-cuts[n], cuts[n+1]-t
    image = backdrop(n in (4, 5)).copy()
    if n in (0, 10):
        image = Image.fromarray(cv2.add(np.asarray(image), np.asarray(halo(t))))
    draw = ImageDraw.Draw(image)

    def text(x, y, title, size, color=WHITE, delay=0, face="msyhbd.ttc", center=False):
        a = ease((s-delay)/.75)
        if a <= 0:
            return
        f = font(size, face)
        ink = tuple(int(int(color[i:i+2], 16)*a) for i in (1,3,5))
        width = draw.textlength(title, font=f)
        x0 = x-width/2 if center else x
        if x0 < 0 or x0+width > W:
            raise ValueError(title)
        draw.text((x, y+36*(1-a)), title, ink, font=f, anchor="mm" if center else "lm")

    def mid(y, title, size, color=WHITE, delay=0, face="msyhbd.ttc"):
        text(960, y, title, size, color, delay, face, True)

    def mono(x, y, title, size=32, color=MINT, delay=0):
        text(x,y,title,size,color,delay,"consola.ttf")

    def desktop(key):
        y = int(220+55*(1-ease(s/.7)))
        draw.rounded_rectangle((818,y-12,1802,y+652), 19, "#1a2b3a", "#4b6277", 2)
        image.paste(shot(key), (830,y))
        mono(830, 925, "QEMU  /  RAMFB     480 × 320     2×", 24, DIM, .35)

    if n not in (0, 1, 5, 10):
        text(112, 86, "OriginOS", 39, WHITE, 0, "segoeuib.ttf")
        mono(1540, 86, "RV64   /   HUGINN", 27, DIM)
        draw.line((112, 145, 1808, 145), "#2a3a4c", 2)
        draw.line((112, 145, 112+1696*t/60, 145), MINT, 3)

    if n == 0:
        mid(500,"OriginOS",156,WHITE,.25,"segoeuib.ttf")
        mid(655,"预测态操作系统原型",39,MINT,1.1,"msyh.ttc")
    elif n == 1:
        mid(440,"一条指令，",100)
        mid(598,"系统能把三件事安排好吗？",100,MINT,.75)
    elif n == 2:
        text(119,310,"列出目录，同时读一份文件。",82)
        text(119,452,"两项完成，再读发布说明。",82,MINT,.75)
        cmd = "$h plan list demo files & read /demo/missing then read /demo/release-note"
        mono(120,687,"huginn>",37,DIM,1.4)
        count = min(len(cmd), int(max(0,s-1.6)*24))
        mono(120,762,cmd[:count]+("_" if int(s*4)%2 else ""),36,WHITE,1.5)
        mono(120,868,"confirm> yes",37,MINT,4.65)
    elif n == 3:
        mid(287,"预测态拆分任务，内核检查资源。",71)
        for i,(x,y,tag,label) in enumerate([(415,499,"PID  3","列目录"), (415,749,"PID  4","读文件"),
                                              (1470,624,"AFTER  2","读发布说明")]):
            start = .55+i*.38
            if s < start:
                continue
            if i < 2:
                pts = [(620,y),(860,y),(1010,624),(1190,624)]
                draw.line(pts,"#37596c",5)
                if s > 2:
                    u = ((s-2)*.55)%1
                    x1 = 620+u*570
                    y1 = y+(624-y)*min(1,max(0,(x1-860)/150))
                    draw.ellipse((x1-10,y1-10,x1+10,y1+10),MINT)
            text(x,y-47,tag,34,MINT if i<2 else DIM,start,"consola.ttf",True)
            text(x,y+35,label,60,WHITE,start+.1,center=True)
        mid(935,"两个工作进程，在单核上交替执行。",43,DIM,3,"msyh.ttc")
    elif n == 4:
        desktop("failure")
        mono(112,301,"01 / 03",56,CORAL)
        text(112,436,"第二步失败了。",72)
        text(112,562,"文件不存在。",48,CORAL,.55)
        text(112,650,"第三步随之跳过。",48,WHITE,1.4)
        mono(112,786,"stage=open   bytes=0",35,DIM,2.1)
    elif n == 5:
        mid(493,"已经做完的，",94)
        mid(640,"还要重来吗？",94,CORAL,.48)
    elif n == 6:
        text(112,312,"只改一处。",96)
        mono(115,500,"$s plan fix 2 /demo/design-note",54,MINT,.5)
        for i,(label,status) in enumerate([("列目录","保留"),("读设计说明","重试"),("读发布说明","继续")]):
            x = 125+575*i
            text(x,703,label,49,WHITE,1.4+i*.45)
            text(x,802,status,54,MINT,1.8+i*.45)
        mono(115,935,"confirm> yes",36,DIM,4.2)
    elif n == 7:
        desktop("plan")
        mono(112,300,"03 / 03",56)
        text(112,432,"全部完成。",82)
        text(112,570,"目录只列了一次。",50,MINT,.5)
        mono(112,721,"design-note     49 B",36,WHITE,1.3)
        mono(112,795,"release-note    29 B",36,WHITE,1.85)
    elif n == 8:
        names = ["plan","switch","result","overlap","raised","minimized","clamped","light"]
        idx = sum(s>=k for k in (.65,1.25,2.5,3.25,4,4.5,5))
        desktop(names[idx])
        text(112,372,"一个进程。",70)
        text(112,482,"两个窗口。",70,MINT,.35)
        text(112,626,"由客户机直接绘制",43,DIM,1,"msyh.ttc")
        mono(112,780,["PLAN","TAB","6 × 7 = 42","MOVE","FOCUS","HIDE","RESTORE","LIGHT"][idx],44)
    elif n == 9:
        mid(400,"你决定做什么。",95)
        mid(566,"系统安排先后。",95,MINT,.55)
        mid(770,"本次演示全程离线",38,DIM,1.3,"msyh.ttc")
    else:
        mid(485,"OriginOS",148,WHITE,0,"segoeuib.ttf")
        mid(635,"Go   /   RISC-V   /   Huginn",36,MINT,.55,"consola.ttf")
        draw.rectangle((0,972,1920,1080), "#050b14")
        mid(1020,"基于 QEMU 实验记录与桌面截帧制作",26,DIM,.85,"msyh.ttc")
    alpha = min(1, (t/.75 if n == 0 else .28+s*5), left/(1.45 if n==10 else .16))
    if alpha < 1:
        image = Image.blend(Image.new("RGB",image.size,"#03060b"),image,max(0,alpha))
    return image


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("music",type=Path)
    parser.add_argument("--ffmpeg",default="ffmpeg")
    parser.add_argument("--preview",action="store_true")
    args = parser.parse_args()
    OUT.mkdir(exist_ok=True)
    if args.preview:
        board = Image.new("RGB",(1440,1080))
        for i,t in enumerate([3,7,13.5,20,26,31,37,42,46,49.6,53,57]):
            board.paste(frame(t).resize((480,270)),(i%3*480,i//3*270))
        board.save(OUT/"preview.jpg",quality=92)
        return
    cmd = [args.ffmpeg,"-v","error","-y","-f","rawvideo","-pix_fmt","rgb24",
           "-s","1920x1080","-r",str(FPS),"-i","-","-i",str(args.music),
           "-c:v","libx264","-crf","16","-preset","veryfast","-pix_fmt","yuv420p",
           "-c:a","aac","-b:a","256k","-movflags","+faststart","-t","60",
           str(OUT/"OriginOS-Launch.mp4")]
    with subprocess.Popen(cmd,stdin=subprocess.PIPE) as p:
        for i in range(FPS*60):
            p.stdin.write(frame(i/FPS).tobytes())
        p.stdin.close()
        if p.wait():
            raise SystemExit("FFmpeg failed")


if __name__ == "__main__":
    main()
