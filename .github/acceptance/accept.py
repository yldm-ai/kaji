"""Real receive/follow processes, 100 errors that get too old after 22 s, a question 3 s before that, a reader taking 0.5 s per event."""
import datetime, json, os, subprocess, sys, tempfile, time, urllib.request
exe, expect, port = sys.argv[1], sys.argv[2], sys.argv[3]
d = tempfile.mkdtemp(); f = d + "/events.jsonl"; home = d + "/home"; os.mkdir(home)
env = dict(os.environ, KAJI_HOME=home, HOME=home)
rec = subprocess.Popen([exe, "control", "receive", "--file", f, "--listen", "127.0.0.1:" + port], env=env)
def post(id, typ, at):
    t = datetime.datetime.fromtimestamp(at, datetime.timezone.utc).isoformat().replace("+00:00", "Z")
    b = json.dumps({"id": id, "type": typ, "time": t, "serverId": "b", "session": {"id": id}}).encode()
    for i in range(60):
        try:
            urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:%s/" % port, b, {"Content-Type": "application/json"}), timeout=5).read(); return
        except urllib.error.HTTPError as e: raise SystemExit("receiver: %s %s" % (e, e.read()))
        except OSError: time.sleep(.5)
    raise SystemExit("receiver did not start")
post("warmup", "session.failed", time.time())
fol = subprocess.Popen([exe, "control", "follow", "--file", f, "--cursor", d + "/c", "--json"], env=env, stdout=subprocess.PIPE, bufsize=0)
time.sleep(3)
start = time.time(); stale = start + 22
for i in range(100): post("old%d" % i, "session.failed", stale - 1800)
asked = None; q = None; late = single = summed = 0; seen = set()
def line():
    b = b""
    while not b.endswith(b"\n"):
        c = os.read(fol.stdout.fileno(), 1)
        if not c: raise SystemExit("follow ended")
        b += c
    return json.loads(b)
import threading
def ask():
    global asked
    time.sleep(max(0, stale - 3 - time.time())); asked = time.time(); post("new", "session.question", asked)
threading.Thread(target=ask, daemon=True).start()
threading.Timer(120, lambda: (print("TIMEOUT"), os._exit(1))).start()
while q is None or single + summed < 100:
    e = line(); now = time.time()
    if e["type"] == "events.backlog": summed += e["backlog"]["count"]
    elif e["id"] == "new": q = now - asked
    else:
        assert e["id"] not in seen; seen.add(e["id"]); single += 1; late += now > stale + .05
    time.sleep(.5)
fol.terminate(); rec.terminate()
print(json.dumps({"build": expect, "one_by_one": single, "too_old_one_by_one": late, "summed_up": summed, "question_after_s": round(q, 1)}), flush=True)
ok = late <= 2 and summed > 0 and q < 6
sys.stdout.flush(); os._exit(0 if ok == (expect == "fixed") else 1)
