use redis::AsyncCommands;
use sqlx::mysql::MySqlPoolOptions;
use std::env;
use std::time::Duration;
use tokio::signal::unix::{signal, SignalKind};

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let db_url = env::var("DATABASE_URL").expect("DATABASE_URL must be set");
    let redis_url = env::var("REDIS_URL").expect("REDIS_URL must be set");

    let pool = MySqlPoolOptions::new()
        .max_connections(5)
        .connect(&db_url)
        .await?;

    let redis_client = redis::Client::open(redis_url)?;
    let mut redis_conn = redis_client.get_multiplexed_async_connection().await?;

    let mut sigterm = signal(SignalKind::terminate())?;
    let mut sigint = signal(SignalKind::interrupt())?;

    println!("async-worker started, polling job_queue...");

    loop {
        tokio::select! {
            _ = sigterm.recv() => {
                println!("SIGTERM received, finishing current cycle and shutting down...");
                break;
            }
            _ = sigint.recv() => {
                println!("SIGINT received, shutting down...");
                break;
            }
            res = redis_conn.brpop::<_, Option<(String, String)>>("job_queue", 2.0) => {
                if let Ok(Some((_queue, job_id_str))) = res {
                    if let Ok(job_id) = job_id_str.parse::<i64>() {
                        println!("Processing job_id={}", job_id);
                        // Simulate async work
                        tokio::time::sleep(Duration::from_millis(500)).await;

                        sqlx::query("UPDATE jobs SET status = 'processed', processed_at = NOW() WHERE id = ?")
                            .bind(job_id)
                            .execute(&pool)
                            .await?;
                        println!("Completed job_id={}", job_id);
                    }
                }
            }
        }
    }

    pool.close().await;
    println!("async-worker stopped cleanly");
    Ok(())
}
