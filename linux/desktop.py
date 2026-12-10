#!/usr/bin/env python3
"""Small desktop client; the background service owns all timers and actions."""
import concurrent.futures
import json
import tkinter as tk
from tkinter import ttk, messagebox
import urllib.request
import pccontrol as pc


def main():
    root = tk.Tk()
    root.title('SmartThings PC Control · Linux')
    root.geometry('660x540')
    root.minsize(540, 450)
    pool = concurrent.futures.ThreadPoolExecutor(max_workers=1)
    frame = ttk.Frame(root, padding=20)
    frame.pack(fill='both', expand=True)
    ttk.Label(frame, text='SmartThings PC Control', font=('', 18, 'bold')).pack(anchor='w')
    ttk.Label(frame, text='CachyOS / Linux · 예약은 백그라운드 서비스에서 실행됩니다.').pack(anchor='w', pady=(6, 18))
    choices = {'종료':'shutdown','재시작':'restart','절전':'suspend','최대 절전':'hibernate',
               '잠금':'lock','화면 끄기':'turnscreenoff','화면 켜기':'turnscreenon',
               '잠들지 않기 (60분)':'awake','잠들지 않기 해제':'awakeoff'}
    choice = tk.StringVar(value='절전')
    ttk.Combobox(frame, textvariable=choice, values=list(choices), state='readonly').pack(fill='x')
    row = ttk.Frame(frame)
    row.pack(fill='x', pady=12)
    ttk.Label(row, text='예약 (분, 0은 기본 유예 적용): ').pack(side='left')
    minutes = tk.StringVar(value='0')
    ttk.Spinbox(row, from_=0, to=4320, textvariable=minutes, width=8).pack(side='left')
    output = tk.Text(frame, height=16, wrap='word', state='disabled')
    def display(text):
        output.configure(state='normal')
        output.delete('1.0','end')
        output.insert('end',text)
        output.configure(state='disabled')
    def api(method, route, body=None):
        cfg = pc.load_config(pc.CONFIG)
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(f'http://127.0.0.1:{cfg.get("port",5001)}/st/v1/{route}',data,
            {'X-PC-Secret':cfg['secret'],'Content-Type':'application/json'},method=method)
        with pc.NO_REDIRECT.open(req, timeout=15) as response:
            return json.dumps(json.load(response), ensure_ascii=False, indent=2)
    def request(method, route, body=None):
        future = pool.submit(api, method, route, body)
        def poll():
            if not future.done():
                root.after(100,poll)
                return
            try:
                display(future.result())
            except Exception:
                display('연결하거나 명령을 실행하지 못했습니다.\n서비스가 실행 중인지 확인해 주세요.\n\n로그 확인:\njournalctl --user -u smartthings-pc-control -n 50\n\n설정 파일:\n'+str(pc.CONFIG))
        poll()
    def execute():
        try:
            delay = pc.integer(int(minutes.get()), 0, 4320)
        except ValueError:
            messagebox.showerror('예약 시간','0~4320 사이의 정수를 입력해 주세요.')
            return
        command = choices[choice.get()]
        if delay and command not in pc.POWER:
            messagebox.showerror('예약','예약은 종료·재시작·절전·최대 절전에서만 지원합니다.')
            return
        request('POST','command',dict(command=command,minutes=delay))
    buttons = ttk.Frame(frame)
    buttons.pack(fill='x', pady=(0,12))
    ttk.Button(buttons,text='실행 / 예약',command=execute).pack(side='left')
    ttk.Button(buttons,text='예약 취소',command=lambda:request('DELETE','schedule')).pack(side='left',padx=8)
    ttk.Button(buttons,text='상태 새로고침',command=lambda:request('GET','status')).pack(side='left')
    output.pack(fill='both',expand=True)
    def close():
        pool.shutdown(wait=False, cancel_futures=True)
        root.destroy()
    root.protocol('WM_DELETE_WINDOW',close)
    request('GET','status')
    root.mainloop()


if __name__ == '__main__':
    main()
