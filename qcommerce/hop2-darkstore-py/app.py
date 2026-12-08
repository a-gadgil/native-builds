import json
import logging
import os
import signal
import sys
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import redis

logging.basicConfig(
    level=logging.INFO,
    format='{"ts":"%(asctime)s","level":"%(levelname)s","service":"hop2-darkstore-py","msg":"%(message)s"}',
    stream=sys.stdout,
)
log = logging.getLogger("hop2")

LISTEN_HOST = os.getenv("LISTEN_HOST", "127.0.0.1")
LISTEN_PORT = int(os.getenv("LISTEN_PORT", "8092"))
REDIS_URL = os.getenv("REDIS_URL", "redis://127.0.0.1:6379/0")
HOP3_URL = os.getenv("HOP3_URL", "http://127.0.0.1:8093/internal/inventory")

rdb = redis.Redis.from_url(REDIS_URL, decode_responses=True)


def seed_default_stores() -> None:
    if not rdb.exists("qc:pincode_stores"):
        rdb.hset(
            "qc:pincode_stores",
            mapping={
                "452001": "IND-VIJ-01",
                "452010": "IND-PAL-02",
                "560034": "BLR-KOR-01",
            },
        )
        log.info("Seeded default dark-store pincode mappings into Redis")


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format, *args):
        return  # Suppress default stderr access logs in favor of JSON stdout

    def send_json(self, status: int, payload: dict) -> None:
        raw = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def fail(self, status: int, env: dict, msg: str) -> None:
        env["status_code"] = 1
        env["failed_hop"] = "hop2-darkstore-py"
        env["error"] = msg
        self.send_json(status, env)

    def do_GET(self):
        if self.path == "/healthz":
            self.send_json(200, {"status": "ok"})
            return
        self.send_json(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/internal/cart":
            self.send_json(404, {"error": "not found"})
            return

        start = time.monotonic()
        length = int(self.headers.get("Content-Length", "0"))
        try:
            env = json.loads(self.rfile.read(length).decode("utf-8"))
        except Exception:
            self.fail(400, {}, "invalid JSON at hop2")
            return

        pincode = str(env.get("pincode", ""))
        try:
            store_id = rdb.hget("qc:pincode_stores", pincode)
        except redis.RedisError as exc:
            self.fail(502, env, f"redis lookup failed: {exc}")
            return

        if not store_id:
            self.fail(422, env, f"pincode {pincode} is not serviceable by any dark store")
            return

        env["store_id"] = store_id

        req = urllib.request.Request(
            HOP3_URL,
            data=json.dumps(env).encode("utf-8"),
            headers={
                "Content-Type": "application/json",
                "X-Request-ID": env.get("request_id", ""),
            },
            method="POST",
        )

        try:
            with urllib.request.urlopen(req, timeout=3.0) as resp:
                downstream = json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            body = exc.read().decode("utf-8", errors="replace")
            try:
                downstream = json.loads(body)
            except Exception:
                self.fail(502, env, f"hop3 HTTP {exc.code}")
                return
            self.send_json(exc.code, downstream)
            return
        except Exception as exc:
            log.error(f"hop3 call failed req={env.get('request_id')}: {exc}")
            self.fail(502, env, f"hop3 unreachable: {exc}")
            return

        latency_ms = int((time.monotonic() - start) * 1000)
        hop2_trace = {
            "hop": 2,
            "service": "hop2-darkstore-py",
            "pid": os.getpid(),
            "latency_ms": latency_ms,
            "status_code": 0,
        }
        downstream["hops"] = [hop2_trace] + downstream.get("hops", [])

        log.info(f"validated store={store_id} req={downstream.get('request_id')}")
        self.send_json(200, downstream)


def main() -> None:
    seed_default_stores()
    server = ThreadingHTTPServer((LISTEN_HOST, LISTEN_PORT), Handler)

    def shutdown_handler(signum, _frame):
        log.info(f"Received signal {signum}, shutting down hop2")
        server.shutdown()

    signal.signal(signal.SIGTERM, shutdown_handler)
    signal.signal(signal.SIGINT, shutdown_handler)

    log.info(f"hop2-darkstore starting on {LISTEN_HOST}:{LISTEN_PORT} -> {HOP3_URL}")
    server.serve_forever()
    server.server_close()


if __name__ == "__main__":
    main()
