import os
import httpx
import psycopg
import redis
from fastapi import FastAPI, HTTPException
from pydantic import BaseModel

app = FastAPI(title="trip-api")

DB_DSN = os.getenv("DB_DSN", "postgresql://ride_user:ride_pass_local@127.0.0.1:5432/ride_hailing")
REDIS_URL = os.getenv("REDIS_URL", "redis://127.0.0.1:6379/0")
FARE_ENGINE_URL = os.getenv("FARE_ENGINE_URL", "http://127.0.0.1:8002")

r = redis.Redis.from_url(REDIS_URL, decode_responses=True)

class RideRequest(BaseModel):
    rider_id: str
    zone_id: str
    distance_km: float

@app.get("/health")
def health():
    r.ping()
    with psycopg.connect(DB_DSN) as conn:
        with conn.cursor() as cur:
            cur.execute("SELECT 1;")
    return {"service": "trip-api", "status": "ok"}

@app.post("/trips")
def create_trip(req: RideRequest):
    # 1. Synchronous call to fare-engine
    try:
        resp = httpx.get(
            f"{FARE_ENGINE_URL}/quote",
            params={"zone_id": req.zone_id, "distance_km": req.distance_km},
            timeout=2.0,
        )
        resp.raise_for_status()
        quote = resp.json()
    except Exception as exc:
        raise HTTPException(status_code=502, detail=f"fare-engine unreachable: {exc}")

    # 2. Synchronous commit to PostgreSQL
    with psycopg.connect(DB_DSN) as conn:
        with conn.cursor() as cur:
            cur.execute(
                """
                INSERT INTO trips (rider_id, zone_id, distance_km, fare_amount, status)
                VALUES (%s, %s, %s, %s, 'DISPATCHING')
                RETURNING trip_id, status;
                """,
                (req.rider_id, req.zone_id, req.distance_km, quote["fare_amount"]),
            )
            trip_id, status = cur.fetchone()
        conn.commit()

    # 3. Asynchronous handoff to dispatch-worker via Redis queue
    r.lpush("dispatch_queue", str(trip_id))

    return {
        "trip_id": trip_id,
        "status": status,
        "fare_amount": quote["fare_amount"],
        "surge": quote["surge"],
    }

@app.get("/trips/{trip_id}")
def get_trip(trip_id: int):
    with psycopg.connect(DB_DSN) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT trip_id, rider_id, zone_id, distance_km, fare_amount, status, driver_id FROM trips WHERE trip_id = %s;",
                (trip_id,),
            )
            row = cur.fetchone()
    if not row:
        raise HTTPException(status_code=404, detail="Trip not found")
    return {
        "trip_id": row[0],
        "rider_id": row[1],
        "zone_id": row[2],
        "distance_km": float(row[3]),
        "fare_amount": float(row[4]),
        "status": row[5],
        "driver_id": row[6],
    }
