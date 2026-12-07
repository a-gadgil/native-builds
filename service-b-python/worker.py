import json
import logging
import os
import signal
import socket
import sys
import time

import psycopg
import redis
from redis.exceptions import ResponseError

logging.basicConfig(
    level=logging.INFO,
    format='{"ts":"%(asctime)s","level":"%(levelname)s","msg":"%(message)s"}',
    stream=sys.stdout,
)
log = logging.getLogger("service-b")

RUNNING = True


def handle_signal(signum, _frame):
    global RUNNING
    log.info(f"Received signal {signum}, finishing current batch before exit")
    RUNNING = False


def ensure_consumer_group(r: redis.Redis, stream: str, group: str) -> None:
    try:
        r.xgroup_create(name=stream, groupname=group, id="0", mkstream=True)
        log.info(f"Created consumer group '{group}' on stream '{stream}'")
    except ResponseError as exc:
        if "BUSYGROUP" not in str(exc):
            raise


def process_entry(conn: psycopg.Connection, stream_id: str, fields: dict) -> None:
    event_id = fields["event_id"]
    event_type = fields["event_type"]
    payload_raw = fields["payload"]
    received_at = fields["received_at"]

    # Validate JSON structure before persisting
    json.loads(payload_raw)

    with conn.cursor() as cur:
        cur.execute(
            """
            INSERT INTO processed_events (event_id, stream_id, event_type, payload, received_at)
            VALUES (%s, %s, %s, %s::jsonb, %s::timestamptz)
            ON CONFLICT (event_id) DO NOTHING
            """,
            (event_id, stream_id, event_type, payload_raw, received_at),
        )
    conn.commit()
    log.info(f"Persisted event_id={event_id} stream_id={stream_id} type={event_type}")


def main() -> None:
    signal.signal(signal.SIGTERM, handle_signal)
    signal.signal(signal.SIGINT, handle_signal)

    redis_url = os.getenv("REDIS_URL", "redis://127.0.0.1:6379/0")
    pg_dsn = os.getenv("POSTGRES_DSN", "postgresql://appuser:apppass@127.0.0.1:5432/appdb")
    stream_key = os.getenv("REDIS_STREAM", "events:stream")
    group_name = os.getenv("REDIS_GROUP", "workers-group")
    consumer_name = os.getenv("CONSUMER_NAME", f"{socket.gethostname()}-{os.getpid()}")

    r = redis.Redis.from_url(redis_url, decode_responses=True)
    ensure_consumer_group(r, stream_key, group_name)

    conn = psycopg.connect(pg_dsn, autocommit=False)
    log.info(f"service-b started consumer={consumer_name} stream={stream_key} group={group_name}")

    try:
        while RUNNING:
            try:
                results = r.xreadgroup(
                    groupname=group_name,
                    consumername=consumer_name,
                    streams={stream_key: ">"},
                    count=10,
                    block=2000,
                )
            except redis.RedisError as exc:
                log.error(f"Redis read error: {exc}")
                time.sleep(1)
                continue

            if not results:
                continue

            for _stream, entries in results:
                for stream_id, fields in entries:
                    try:
                        if conn.closed:
                            conn = psycopg.connect(pg_dsn, autocommit=False)
                        process_entry(conn, stream_id, fields)
                        r.xack(stream_key, group_name, stream_id)
                    except Exception as exc:
                        conn.rollback()
                        log.error(f"Failed stream_id={stream_id}: {exc}")
                        time.sleep(1)
    finally:
        conn.close()
        r.close()
        log.info("service-b stopped cleanly")


if __name__ == "__main__":
    main()
