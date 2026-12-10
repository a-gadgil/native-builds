import os
import redis
from fastapi import FastAPI

app = FastAPI(title="fare-engine")
r = redis.Redis.from_url(os.getenv("REDIS_URL", "redis://127.0.0.1:6379/0"), decode_responses=True)

BASE_FARE = 40.0
PER_KM_RATE = 14.0

@app.get("/health")
def health():
    r.ping()
    return {"service": "fare-engine", "status": "ok"}

@app.get("/quote")
def get_quote(zone_id: str, distance_km: float):
    raw_surge = r.get(f"surge:{zone_id}")
    surge = float(raw_surge) if raw_surge else 1.0
    fare = round((BASE_FARE + (distance_km * PER_KM_RATE)) * surge, 2)
    return {"zone_id": zone_id, "distance_km": distance_km, "surge": surge, "fare_amount": fare}
