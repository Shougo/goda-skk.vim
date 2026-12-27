#!/usr/bin/env python3
"""Drive a real Vim or Neovim in a pseudo terminal.

usage: drive.py EDITOR VIMRC STEPS_JSON

STEPS_JSON is a list of [keys, seconds to wait after them]. The pty is
drained all the time, until the editor is gone, so that it never blocks on its
output. When the driver itself is stuck, it ends with its stack.
"""
import faulthandler, fcntl, json, os, pty, select, struct, sys, termios, time


def main():
    editor, vimrc, steps = sys.argv[1], sys.argv[2], json.loads(sys.argv[3])
    # Not the timeout of go test, which does not tell where this waits.
    faulthandler.dump_traceback_later(60 + sum(wait for _, wait in steps), exit=True)
    pid, fd = pty.fork()
    if pid == 0:
        os.environ["TERM"] = "xterm-256color"
        os.execvp(editor, [editor, "-u", vimrc, "-i", "NONE", "-N", "-n"])
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 100, 0, 0))

    def drain(seconds):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            r, _, _ = select.select([fd], [], [], 0.05)
            if r:
                try:
                    if not os.read(fd, 65536):
                        return False
                except OSError:
                    return False
        return True

    alive = drain(1.5)
    for keys, wait in steps:
        if not alive:
            break
        os.write(fd, keys.encode())
        alive = drain(wait)
    if alive:
        os.write(fd, b"\x1b:qa!\r")
        drain(1.0)
    try:
        os.kill(pid, 9)
    except OSError:
        pass
    # On macOS, a process does not end, even when killed, until the output it
    # left in the pty is read: go on reading it while waiting.
    end = time.monotonic() + 10
    while os.waitpid(pid, os.WNOHANG)[0] == 0:
        if time.monotonic() > end:
            sys.exit("the editor killed does not end")
        if not drain(0.05):
            time.sleep(0.05)


main()
