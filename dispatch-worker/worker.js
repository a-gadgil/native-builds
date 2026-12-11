const { Client } = require("pg");
const { createClient } = require("redis");

const DATABASE_URL = process.env.DATABASE_URL;
const REDIS_URL = process.env.REDIS_URL;
const RIDERS = ["Rohan K.", "Priya S.", "Vikram M.", "Ananya D."];

let isShuttingDown = false;

async function main() {
  const pgClient = new Client({ connectionString: DATABASE_URL });
  await pgClient.connect();

  const redisClient = createClient({ url: REDIS_URL });
  redisClient.on("error", (err) => console.error("[Redis Error]", err));
  await redisClient.connect();

  console.log("[dispatch-worker] Connected to PostgreSQL and Redis. Waiting for order_events...");

  const shutdown = async (signal) => {
    if (isShuttingDown) return;
    isShuttingDown = true;
    console.log(`[dispatch-worker] Received ${signal}. Finishing current cycle and closing connections...`);
    try {
      await redisClient.quit();
      await pgClient.end();
      console.log("[dispatch-worker] Clean shutdown complete.");
      process.exit(0);
    } catch (err) {
      console.error("[dispatch-worker] Error during shutdown:", err);
      process.exit(1);
    }
  };

  process.on("SIGTERM", () => shutdown("SIGTERM"));
  process.on("SIGINT", () => shutdown("SIGINT"));

  while (!isShuttingDown) {
    try {
      // 5-second timeout allows the loop to check isShuttingDown cleanly
      const result = await redisClient.brPop("order_events", 5);
      if (!result) continue;

      const event = JSON.parse(result.element);
      console.log(`[dispatch-worker] Picked up event: ${event.event_type} for order_id=${event.order_id}`);

      // Simulate rider matching latency (1.5s)
      await new Promise((resolve) => setTimeout(resolve, 1500));

      const assignedRider = RIDERS[event.order_id % RIDERS.length];
      await pgClient.query(
        `UPDATE orders
         SET status = 'RIDER_ASSIGNED', rider_name = $1, updated_at = NOW()
         WHERE id = $2;`,
        [assignedRider, event.order_id]
      );

      console.log(`[dispatch-worker] Order #${event.order_id} assigned to rider ${assignedRider}`);
    } catch (err) {
      if (!isShuttingDown) {
        console.error("[dispatch-worker] Processing error:", err);
        await new Promise((resolve) => setTimeout(resolve, 2000));
      }
    }
  }
}

main().catch((err) => {
  console.error("[dispatch-worker] Fatal startup error:", err);
  process.exit(1);
});
