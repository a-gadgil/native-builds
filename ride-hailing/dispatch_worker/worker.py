import os
import time
import psycopg
import redis

DB_DSN = os.getenv("DB_DSN", "postgresql://ride_user:ride_pass_local@127.0.0.1:5432/ride_hailing")
REDIS_URL = os.getenv("REDIS_URL", "redis://127.0.0.1:6379/0")

r = redis.Redis.from_url(REDIS_URL, decode_responses=True)

def run():
    print("dispatch-worker started, waiting on dispatch_queue...", flush=True)
    while True:
        item = r.brpop("dispatch_queue", timeout=5)
        if not item:
            continue
        _, trip_id_str = item
        trip_id = int(trip_id_str)
        time.sleep(1.5)  # Simulate geo-matching latency
        driver_id = f"DRV-{100 + (trip_id % 899)}"

        with psycopg.connect(DB_DSN) as conn:
            with conn.cursor() as cur:
                cur.execute(
                    """
                    UPDATE trips
                    SET status = 'DRIVER_ASSIGNED', driver_id = %s, updated_at = NOW()
                    WHERE trip_id = %s;
                    """,
                    (driver_id, trip_id),
                )
            conn.commit()
        print(f"Trip {trip_id} assigned to {driver_id}", flush=True)

if __name__ == "__main__":
    run()
