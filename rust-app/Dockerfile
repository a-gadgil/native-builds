# --- Stage 1: Builder ---
FROM rust:1-slim-bookworm AS builder
WORKDIR /app

# 1. Cache dependencies first
COPY Cargo.toml Cargo.lock* ./
RUN mkdir src && echo "fn main() {}" > src/main.rs
RUN cargo build --release && rm -rf src

# 2. Build actual application source
COPY src ./src
# Touch main.rs so Cargo recognizes it is newer than the dummy binary
RUN touch src/main.rs && cargo build --release

# --- Stage 2: Runtime ---
FROM debian:bookworm-slim AS runtime

RUN useradd --create-home --shell /bin/bash appuser
WORKDIR /app

COPY --from=builder /app/target/release/rust-api-lab /usr/local/bin/rust-api-lab

USER appuser
ENV PORT=8080
EXPOSE 8080

CMD ["rust-api-lab"]
