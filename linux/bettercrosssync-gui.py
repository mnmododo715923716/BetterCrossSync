#!/usr/bin/env python3
"""Optional desktop front end. The adjacent Go client owns all credentials and I/O."""

import json
import os
from pathlib import Path
import queue
import re
import socket
import subprocess
import threading
import tkinter as tk
from tkinter import filedialog, messagebox, ttk


CLIENT = str(Path(__file__).resolve().with_name("bettercrosssync"))
LANG = next((os.environ[k] for k in ("LC_ALL", "LC_MESSAGES", "LANG") if os.getenv(k)), "")
INK, MUTED, BLUE, BG = "#172c46", "#52657b", "#1457c5", "#f5f8fc"


def tr(en, zh):
    return zh if LANG.lower().startswith("zh") else en


class App:
    def __init__(self, root):
        self.root = root
        self.events = queue.Queue()
        self.child = None
        self.pending = set()
        self.profile = None
        self.devices = []
        self.sending = False
        self.stopping = False
        root.title("BetterCrossSync")
        root.configure(bg=BG)
        root.minsize(580, 530)
        root.option_add("*Font", "{Sans} 10")
        style = ttk.Style(root)
        style.theme_use("clam")
        style.configure("TCombobox", padding=4, arrowsize=15, foreground=INK, arrowcolor=BLUE)
        style.map("TCombobox", fieldbackground=[("disabled", "#ebeff5"), ("readonly", "white")],
                  foreground=[("disabled", MUTED), ("readonly", INK)])
        bar = tk.Frame(root, bg=INK, padx=26, pady=18)
        bar.pack(fill="x")
        tk.Label(bar, text="BetterCrossSync", font=("Sans", 16, "bold"),
                 bg=INK, fg="white").pack(side="left")
        self.state = tk.Label(bar, text=tr("Starting…", "正在启动…"), bg=INK, fg="#b5d3ff")
        self.state.pack(side="right")
        self.body = tk.Frame(root, bg=BG, padx=28, pady=20)
        self.body.pack(fill="both", expand=True)
        self.command("profile")
        self.drain()
        self.tick()

    def command(self, action, *args, secret=None):
        """Only the UI thread touches widgets. Never pass the key in argv or environment."""
        if action in self.pending:
            return
        self.pending.add(action)

        def worker():
            try:
                result = subprocess.run([CLIENT, action, *args], input=secret or b"",
                                        capture_output=True, timeout={"send": None, "status": 4}.get(action, 25))
                if result.returncode:
                    result = None
                elif action in ("profile", "status"):
                    result = json.loads(result.stdout)
                else:
                    result = True
            except (OSError, ValueError, subprocess.TimeoutExpired):
                result = None
            self.events.put((action, result))

        threading.Thread(target=worker, daemon=True).start()

    def drain(self):
        while not self.events.empty():
            action, result = self.events.get_nowait()
            self.pending.discard(action)
            if action == "profile":
                self.profile = result
                for widget in self.body.winfo_children():
                    widget.destroy()
                if result:
                    self.dashboard()
                else:
                    self.signin()
            elif action == "status" and self.profile and "logout" not in self.pending:
                self.update_status(result)
            elif action == "login":
                if result:
                    self.command("profile")
                else:
                    self.login_button.configure(state="normal")
                    self.note.configure(text=tr("Sign-in failed. Check the address, pin and key.",
                                                "登录失败，请检查服务器地址、证书指纹和密钥。"))
            elif action == "logout":
                if result:
                    self.profile = None
                    self.command("profile")
                else:
                    self.note.configure(text=tr("Stop sync before signing out.", "请先停止同步，再退出登录。"))
            elif action == "send":
                self.sending = False
                self.note.configure(text=tr("Sent. Check the receiving device.", "已发出，请在接收端确认。") if result
                                    else tr("Send failed. Check the file and recipient.", "发送失败，请检查文件及接收设备。"))
                self.enable_send()
                self.command("status")
            elif action == "received" and result is self.child and not self.sending:
                self.note.configure(text=tr("File received and verified.", "文件已接收，校验通过。"))
            elif action == "exit" and result is self.child:
                if not self.stopping and self.profile:
                    self.note.configure(text=tr("Sync stopped. Check credentials, or try Files only.",
                                                "同步中断，请检查登录凭据，或尝试仅传文件。"))
                self.child = None
                self.stopping = False
                self.command("status")
        self.root.after(80, self.drain)

    def tick(self):
        if self.profile and "logout" not in self.pending:
            self.command("status")
        self.root.after(1800, self.tick)

    def label(self, text, title=False, color=INK):
        w = tk.Label(self.body, text=text, bg=BG, fg=color, justify="left", anchor="w",
                     font=("Sans", 13 if title else 10, "bold" if title else "normal"), wraplength=510)
        w.pack(fill="x", pady=(2, 5))
        return w

    def button(self, text, command):
        w = tk.Button(self.body, text=text, command=command, bg=BLUE, fg="white", bd=0,
                      activebackground="#124396", activeforeground="white", relief="flat",
                      disabledforeground="#a7c5ed", pady=8, cursor="hand2", highlightthickness=0)
        w.pack(fill="x", pady=(4, 8))
        return w

    def field(self, label, value="", password=False):
        self.label(label)
        w = tk.Entry(self.body, relief="flat", bg="white", fg=INK, highlightthickness=1,
                     highlightbackground="#cad7e6", highlightcolor=BLUE,
                     exportselection=False, show="•" if password else "")
        w.pack(fill="x", ipady=6, pady=(0, 9))
        w.insert(0, value)
        return w

    def signin(self):
        self.state.configure(text=tr("Signed out", "未登录"), fg="#b5d3ff")
        self.label(tr("Connect to a relay", "登录自建中继"), title=True)
        self.host = self.field(tr("Server · host:port", "服务器 · 地址及端口"))
        self.name = self.field(tr("Device name", "本机名称"), socket.gethostname()[:64])
        self.pin = self.field(tr("SHA-256 fingerprint from your server terminal", "服务器终端显示的 SHA-256 证书指纹"))
        self.key = self.field(tr("Login key from .env", "登录密钥 · CROSSSYNC_LOGIN_KEY"), password=True)
        self.key.bind("<Return>", lambda _: self.login())
        self.login_button = self.button(tr("Sign in", "登录"), self.login)
        self.note = self.label(tr("Use the full fingerprint and secret key. Each has 64 hex digits.",
                                  "指纹和密钥均为 64 位十六进制字符串，请分开填写。"), color=MUTED)
        self.host.focus_set()

    def login(self):
        if "login" in self.pending:
            return
        key = self.key.get().strip()
        pin = re.sub(r"[\s:]", "", self.pin.get())
        host, name = self.host.get().strip(), self.name.get().strip()
        if not host or not name or not all(re.fullmatch("[a-fA-F0-9]{64}", x) for x in (key, pin)):
            self.note.configure(text=tr("Check all fields. Both the fingerprint and key must have 64 hex digits.",
                                        "请将各项填写完整，指纹和密钥均需 64 位十六进制字符。"))
            return
        if key.lower() in (host + " " + name + " " + pin).lower():
            self.note.configure(text=tr("Enter the secret only in the login key field.", "请仅在登录密钥栏填写密钥。"))
            return
        self.key.delete(0, "end")
        self.login_button.configure(state="disabled")
        self.note.configure(text=tr("Verifying relay…", "正在验证中继…"))
        self.command("login", "--server", host, "--fingerprint", pin, "--name", name,
                     secret=(key + "\n").encode("ascii"))

    def dashboard(self):
        self.state.configure(text=tr("Checking…", "检查中…"))
        self.label(self.profile["name"], title=True)
        self.label(self.profile["server"], color=MUTED)
        self.label(tr("Clipboard", "剪贴板"))
        self.mode = ttk.Combobox(self.body, state="readonly", values=[
            tr("Automatic", "自动检测"), tr("Files only", "仅传文件"), "Wayland", "X11"])
        self.mode.current(0)
        self.mode.pack(fill="x", ipady=3)
        self.label(tr("Clipboard updates go to all other devices on this relay.",
                      "开启剪贴板同步后，内容将发给中继上的所有其他在线设备。"), color=MUTED)
        self.toggle = self.button(tr("Start sync", "启动同步"), self.toggle_sync)
        self.toggle.configure(state="disabled")
        ttk.Separator(self.body).pack(fill="x", pady=10)
        self.label(tr("Send to one device", "定向发送文件"), title=True)
        self.dest = ttk.Combobox(self.body, state="readonly")
        self.dest.pack(fill="x", ipady=3)
        self.dest.bind("<<ComboboxSelected>>", lambda _: self.enable_send())
        self.send = self.button(tr("Choose file and send", "选择文件并发送"), self.send_file)
        self.send.configure(state="disabled")
        self.download = self.label("", color=MUTED)
        self.note = self.label("", color=BLUE)
        self.logout = ttk.Button(self.body, text=tr("Forget login", "退出并忘记登录"),
                                 command=lambda: self.command("logout"), state="disabled")
        self.logout.pack(anchor="e", pady=4)
        self.command("status")

    def update_status(self, data):
        external = data is not None and not self.child
        active = data is not None or bool(self.child)
        connected = bool(data and data.get("connected"))
        state = tr("Connected", "已连接") if connected else (
            tr("Connecting…", "连接中…") if active else tr("Stopped", "已停止"))
        self.state.configure(text=state, fg="#80efca" if connected else "#b5d3ff")
        self.mode.configure(state="disabled" if active else "readonly")
        self.logout.configure(state="disabled" if active else "normal")
        self.toggle.configure(state="disabled" if self.stopping or external or self.sending else "normal",
                              text=tr("Running outside this window", "同步由外部程序启动") if external else (
                                  tr("Stop sync", "停止同步") if active else tr("Start sync", "启动同步")))
        folder = (data or {}).get("downloadDir") or "~/Downloads/BetterCrossSync"
        self.download.configure(text=tr("Downloads · ", "收件目录 · ") + folder)
        devices = (data.get("devices") or []) if connected else []
        if devices != self.devices or not devices:
            selected = self.destination()
            self.devices = devices
            self.dest.configure(values=[f"{d['name'][:30]}  ·  {d['id']}" for d in devices])
            self.dest.set(tr("Select a recipient", "选择收件设备") if devices
                          else tr("No other devices online", "暂无其他在线设备"))
            for i, device in enumerate(devices):
                if device["id"] == selected:
                    self.dest.current(i)
        self.enable_send()

    def toggle_sync(self):
        self.note.configure(text="")
        if self.child:
            self.stopping = True
            self.child.terminate()
            self.toggle.configure(state="disabled")
            return
        backend = ("auto", "off", "wayland", "x11")[self.mode.current()]
        try:
            proc = subprocess.Popen([CLIENT, "run", "--clipboard", backend],
                                    stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        except OSError:
            self.note.configure(text=tr("Could not start the client.", "无法启动客户端。"))
            return
        self.child = proc
        self.update_status(None)

        def wait():
            with proc.stderr:
                for line in proc.stderr:
                    if b"Received and verified" in line:
                        self.events.put(("received", proc))
            proc.wait()
            self.events.put(("exit", proc))

        threading.Thread(target=wait, daemon=True).start()

    def destination(self):
        i = self.dest.current()
        return self.devices[i]["id"] if 0 <= i < len(self.devices) else None

    def enable_send(self):
        self.send.configure(state="normal" if self.destination() and not self.sending and not self.stopping else "disabled")

    def send_file(self):
        target = self.destination()
        path = filedialog.askopenfilename(parent=self.root, title=tr("Send file", "发送文件"))
        if path and target and target == self.destination() and not self.stopping:
            self.sending = True
            self.enable_send()
            self.toggle.configure(state="disabled")
            self.note.configure(text=tr("Sending…", "正在发送…"))
            self.command("send", "--to", target, os.path.abspath(path))

    def close(self):
        # A client found via status might belong to a terminal or another window.
        if self.child and self.child.poll() is None:
            self.child.terminate()
            try:
                self.child.wait(timeout=4)
            except subprocess.TimeoutExpired:
                self.child.kill()
                self.child.wait()


if __name__ == "__main__":
    window = tk.Tk()
    if not os.access(CLIENT, os.X_OK):
        window.withdraw()
        messagebox.showerror("BetterCrossSync", tr("Place the executable bettercrosssync next to this launcher.",
                                                   "请将可执行文件 bettercrosssync 放在启动器同一目录。"))
        window.destroy()
    else:
        app = App(window)
        try:
            window.mainloop()
        finally:
            app.close()
