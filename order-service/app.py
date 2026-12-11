import json
import os
from contextlib import asynccontextmanager
from fastapi import FastAPI, HTTPException
from pydantic import BaseModel, Field
import psycopg
from psycopg.rows import dict_row
import redis

DATABASE_URL = os.environ["DATABASE_URL"]
REDIS_URL = os.environ["REDIS_URL"]

redis_client = redis.Redis.from_url(REDIS_URL, decode_responses=True)


class OrderRequest(BaseModel):
    customer_name: str = Field(..., min_length=1, max_length=100)
    menu_item_id: int = Field(..., gt=0)
    quantity: int = Field(..., gt=0, le=20)


@asynccontextmanager
async def lifespan(app: FastAPI):
    # Verify dependencies on startup
    redis_client.ping()
    with psycopg.connect(DATABASE_URL) as conn:
        with conn.cursor() as cur:
            cur.execute("SELECT 1;")
    yield
    redis_client.close()


app = FastAPI(title="Order Service", lifespan=lifespan)


@app.get("/health")
def health():
    return {"status": "ok", "service": "order-service"}


@app.get("/api/v1/menu")
def get_menu():
    cache_key = "menu:active"
    cached = redis_client.get(cache_key)
    if cached:
        return {"source": "redis-cache", "items": json.loads(cached)}

    with psycopg.connect(DATABASE_URL, row_factory=dict_row) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT id, restaurant_name, item_name, price_paise "
                "FROM menu_items WHERE is_available = TRUE ORDER BY id;"
            )
            items = cur.fetchall()

    redis_client.setex(cache_key, 30, json.dumps(items))
    return {"source": "postgres", "items": items}


@app.post("/api/v1/orders", status_code=201)
def create_order(payload: OrderRequest):
    with psycopg.connect(DATABASE_URL, row_factory=dict_row) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT id, item_name, price_paise, is_available "
                "FROM menu_items WHERE id = %s;",
                (payload.menu_item_id,),
            )
            item = cur.fetchone()
            if not item or not item["is_available"]:
                raise HTTPException(status_code=404, detail="Menu item unavailable")

            total_paise = item["price_paise"] * payload.quantity
            cur.execute(
                """
                INSERT INTO orders (customer_name, menu_item_id, quantity, total_paise, status)
                VALUES (%s, %s, %s, %s, 'CONFIRMED')
                RETURNING id, status, total_paise, created_at;
                """,
                (payload.customer_name, item["id"], payload.quantity, total_paise),
            )
            order = cur.fetchone()
        conn.commit()

    # Push post-order event asynchronously for dispatch-worker
    event = {
        "event_type": "order.placed",
        "order_id": order["id"],
        "customer_name": payload.customer_name,
        "item_name": item["item_name"],
        "quantity": payload.quantity,
        "total_paise": order["total_paise"],
    }
    redis_client.lpush("order_events", json.dumps(event))

    return {
        "order_id": order["id"],
        "status": order["status"],
        "total_paise": order["total_paise"],
        "created_at": order["created_at"].isoformat(),
    }


@app.get("/api/v1/orders/{order_id}")
def get_order(order_id: int):
    with psycopg.connect(DATABASE_URL, row_factory=dict_row) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT id, customer_name, menu_item_id, quantity, total_paise, status, rider_name, updated_at "
                "FROM orders WHERE id = %s;",
                (order_id,),
            )
            order = cur.fetchone()
            if not order:
                raise HTTPException(status_code=404, detail="Order not found")
            order["updated_at"] = order["updated_at"].isoformat()
            return order
