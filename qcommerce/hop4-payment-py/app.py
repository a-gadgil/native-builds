import json
import logging
import os
import secrets
import signal
import sys
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

logging.basicConfig(
    level=logging.INFO,
    format='{"ts":"%(asctime)s","level":"%(levelname)s","service":"hop4-payment-py","msg":"%(message)s"}',
    stream=sys.stdout,
)
log = logging.getLogger("hop4")

LISTEN_HOST = os.getenv("LISTEN_HOST", "127.0.0.1")
LISTEN_PORT = int(os.getenv("LISTEN_PORT", "8094"))
HOP5_URL = os.getenv("HOP5_URL", "http://127.0.0.1:8095/internal/orders")


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format, *args):
        return

    def send_json(self, status: int, payload: dict) -> None:
        raw = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def fail(self, status: int, env: dict, msg: str) -> None:
        env["status_code"] = 1
        env["failed_hop"] = "hop4-payment-py"
        env["error"] = msg
        self.send_json(status, env)

    def do_GET(self):
        if self.path == "/healthz":
            self.send_json(200, {"status": "ok"})
            return
        self.send_json(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/internal/payment":
            self.send_json(404, {"error": "not found"})
            return

        start = time.monotonic()
        length = int(self.headers.get("Content-Length", "0"))
        try:
            env = json.loads(self.rfile.read(length).decode("utf-8"))
        except Exception:
            self.fail(400, {}, "invalid JSON at hop4")
            return

        token = str(env.get("payment_token", ""))
        if not token or token.startswith("fail_"):
            self.fail(402, env, f"payment declined for token '{token}'")
            return

        env["payment_ref"] = f"pay_{secrets.token_hex(6)}"

        req = urllib.request.Request(
            HOP5_URL,
            data=json.dumps(env).encode("utf-8"),
            headers={
                "Content-Type": "application/json",
                "X-Request-ID": env.get("request_id", ""),
            },
            method="POST",
        )

        try:
            with urllib.request.urlopen(req, timeout=1.2) as resp:
                downstream = json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            body = exc.read().decode("utf-8", errors="replace")
            try:
                downstream = json.loads(body)
            except Exception:
                self.fail(502, env, f"hop5 HTTP {exc.code}")
                return
            self.send_json(exc.code, downstream)
            return
        except Exception as exc:
            log.error(f"hop5 call failed req={env.get('request_id')}: {exc}")
            self.fail(502, env, f"hop5 unreachable: {exc}")
            return

        latency_ms = int((time.monotonic() - start) * 1000)
        hop4_trace = {
            "hop": 4,
            "service": "hop4-payment-py",
            "pid": os.getpid(),
            "latency_ms": latency_ms,
            "status_code": 0,
        }
        downstream["hops"] = [hop4_trace] + downstream.get("hops", [])

        log.info(f"authorized payment_ref={env['payment_ref']} req={downstream.get('request_id')}")
        self.send_json(200, downstream)


def main() -> None:
    server = ThreadingHTTPServer((LISTEN_HOST, LISTEN_PORT), Handler)

    def shutdown_handler(signum, _frame):
        log.info(f"Received signal {signum}, shutting down hop4")
        server.shutdown()

    signal.signal(signal.SIGTERM, shutdown_handler)
    signal.signal(signal.SIGINT, shutdown_handler)

    log.info(f"hop4-payment starting on {LISTEN_HOST}:{LISTEN_PORT} -> {HOP5_URL}")
    server.serve_forever()
    server.server_close()


if __name__ == "__main__":
    main()
