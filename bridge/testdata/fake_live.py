"""Run the AlsctlBridge Remote Script outside Live, for tests.

Stubs the tiny part of Live's _Framework and Song API the tests touch, starts
the script's socket server on an ephemeral 127.0.0.1 port (never 9877), prints
"READY <port>" and pumps update_display() on the main thread, the way Live does,
until stdin closes.

usage: python3 -I fake_live.py PATH/TO/AlsctlBridge/__init__.py
"""
import importlib.util
import sys
import threading
import time
import types


class _Param(object):
    def __init__(self, value):
        self.value = value


class _Mixer(object):
    def __init__(self):
        self.volume = _Param(0.85)
        self.panning = _Param(0.0)


class _Track(object):
    def __init__(self):
        self.mixer_device = _Mixer()
        self.name = "Main"


class FakeSong(object):
    def __init__(self):
        self.tempo = 120.0
        self.signature_numerator = 4
        self.signature_denominator = 4
        self.tracks = []
        self.return_tracks = []
        self.scenes = []
        self.master_track = _Track()
        self.is_playing = False
        self.file_path = ""
        self.undo_steps = 0

    def begin_undo_step(self):
        self.undo_steps += 1

    def end_undo_step(self):
        pass


class ControlSurface(object):
    def __init__(self, c_instance):
        self._song_obj = c_instance

    def song(self):
        return self._song_obj

    def log_message(self, msg):
        sys.stderr.write("LOG " + str(msg) + "\n")

    def show_message(self, msg):
        pass

    def update_display(self):
        pass

    def disconnect(self):
        pass


def main():
    framework = types.ModuleType("_Framework")
    cs = types.ModuleType("_Framework.ControlSurface")
    cs.ControlSurface = ControlSurface
    framework.ControlSurface = cs
    sys.modules["_Framework"] = framework
    sys.modules["_Framework.ControlSurface"] = cs

    spec = importlib.util.spec_from_file_location("AlsctlBridge", sys.argv[1])
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    mod.DEFAULT_PORT = 0  # ephemeral port: never the real 9877
    mod.HOST = "127.0.0.1"

    song = FakeSong()
    surface = mod.create_instance(song)
    port = surface.server.getsockname()[1]
    sys.stdout.write("READY %d\n" % port)
    sys.stdout.flush()

    done = threading.Event()

    def watch_stdin():
        sys.stdin.read()
        done.set()

    threading.Thread(target=watch_stdin, daemon=True).start()
    deadline = time.time() + 120
    while not done.is_set() and time.time() < deadline:
        surface.update_display()
        time.sleep(0.005)
    surface.disconnect()


if __name__ == "__main__":
    main()
