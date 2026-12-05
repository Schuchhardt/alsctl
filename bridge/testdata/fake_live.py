"""Run the AlsctlBridge Remote Script outside Live, for tests.

Stubs the tiny part of Live's _Framework, Live.Base.Timer and Song API the
tests touch, starts the script's socket server on an ephemeral 127.0.0.1 port
(never 9877), prints "READY <port>" and pumps update_display() on the main
thread every FAKE_TICK_MS (default 100, like Live), firing started timers about
every millisecond, until stdin closes.

usage: python3 -I fake_live.py PATH/TO/AlsctlBridge/__init__.py
"""
import importlib.util
import os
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
    """FAKE_TEMPO=sync (default) applies tempo writes at once, async applies
    them on the next tick, stuck never applies them."""

    def __init__(self):
        self._tempo = 120.0
        self._pending_tempo = None
        self.tempo_mode = os.environ.get("FAKE_TEMPO", "sync")
        self.signature_numerator = 4
        self.signature_denominator = 4
        self.tracks = []
        self.return_tracks = []
        self.scenes = []
        self.master_track = _Track()
        self.is_playing = False
        self.file_path = ""
        self.undo_steps = 0

    @property
    def tempo(self):
        return self._tempo

    @tempo.setter
    def tempo(self, value):
        if self.tempo_mode == "sync":
            self._tempo = value
        elif self.tempo_mode == "async":
            self._pending_tempo = value
        # "stuck": ignored

    def apply_pending(self):
        if self._pending_tempo is not None:
            self._tempo, self._pending_tempo = self._pending_tempo, None

    def start_playing(self):
        self.is_playing = True

    def stop_playing(self):
        self.is_playing = False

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


class FakeTimer(object):
    instances = []

    def __init__(self, callback=None, interval=1, repeat=False):
        self.callback = callback
        self.interval = interval
        self.running = False
        FakeTimer.instances.append(self)

    def start(self):
        self.running = True

    def stop(self):
        self.running = False


def main():
    live = types.ModuleType("Live")
    live.Base = types.SimpleNamespace(Timer=FakeTimer)
    sys.modules["Live"] = live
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
    tick = float(os.environ.get("FAKE_TICK_MS", "100")) / 1000.0
    deadline = time.time() + 120
    next_tick = time.time()
    while not done.is_set() and time.time() < deadline:
        now = time.time()
        if now >= next_tick:
            song.apply_pending()
            surface.update_display()
            next_tick = now + tick
        for timer in list(FakeTimer.instances):
            if timer.running:
                timer.callback()
        time.sleep(0.001)
    surface.disconnect()


if __name__ == "__main__":
    main()
