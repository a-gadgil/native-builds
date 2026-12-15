import os
import sqlite3
from pathlib import Path
from typing import Iterator

from fastapi import FastAPI, Header, HTTPException, Request
from fastapi.responses import Response, StreamingResponse

APP_NAME = "acoustics"
DATA_DIR = Path(os.getenv("ACOUSTICS_DATA_DIR", "/var/lib/acoustics"))
DB_PATH = Path(os.getenv("ACOUSTICS_DB_PATH", str(DATA_DIR / "db" / "acoustics.db")))
MEDIA_DIR = Path(os.getenv("ACOUSTICS_MEDIA_DIR", str(DATA_DIR / "media")))

CHUNK_SIZE = 64 * 1024  # 64 KiB stream chunks

app = FastAPI(title="Acoustics Streaming API", version="0.1.0")


def get_db_connection() -> sqlite3.Connection:
    DB_PATH.parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(DB_PATH)
    conn.row_factory = sqlite3.Row
    return conn


def init_db() -> None:
    with get_db_connection() as conn:
        conn.execute(
            """
            CREATE TABLE IF NOT EXISTS tracks (
                id TEXT PRIMARY KEY,
                title TEXT NOT NULL,
                artist TEXT NOT NULL,
                filename TEXT NOT NULL,
                duration_sec INTEGER NOT NULL DEFAULT 0
            )
            """
        )
        conn.execute(
            """
            CREATE TABLE IF NOT EXISTS playlists (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL
            )
            """
        )
        conn.execute(
            """
            CREATE TABLE IF NOT EXISTS playlist_tracks (
                playlist_id TEXT NOT NULL,
                track_id TEXT NOT NULL,
                position INTEGER NOT NULL,
                PRIMARY KEY (playlist_id, track_id)
            )
            """
        )
        conn.commit()


@app.on_event("startup")
def on_startup() -> None:
    MEDIA_DIR.mkdir(parents=True, exist_ok=True)
    init_db()


@app.get("/health")
def health() -> dict[str, str]:
    return {"status": "ok", "service": APP_NAME}


@app.get("/tracks")
def list_tracks() -> list[dict]:
    with get_db_connection() as conn:
        rows = conn.execute(
            "SELECT id, title, artist, filename, duration_sec FROM tracks ORDER BY title"
        ).fetchall()
    return [dict(row) for row in rows]


@app.get("/playlists")
def list_playlists() -> list[dict]:
    with get_db_connection() as conn:
        playlists = conn.execute("SELECT id, name FROM playlists ORDER BY name").fetchall()
        result = []
        for pl in playlists:
            tracks = conn.execute(
                """
                SELECT t.id, t.title, t.artist, pt.position
                FROM playlist_tracks pt
                JOIN tracks t ON t.id = pt.track_id
                WHERE pt.playlist_id = ?
                ORDER BY pt.position
                """,
                (pl["id"],),
            ).fetchall()
            result.append(
                {
                    "id": pl["id"],
                    "name": pl["name"],
                    "tracks": [dict(t) for t in tracks],
                }
            )
    return result


def iter_file_range(file_path: Path, start: int, end: int) -> Iterator[bytes]:
    remaining = end - start + 1
    with file_path.open("rb") as f:
        f.seek(start)
        while remaining > 0:
            to_read = min(CHUNK_SIZE, remaining)
            data = f.read(to_read)
            if not data:
                break
            remaining -= len(data)
            yield data


def guess_media_type(filename: str) -> str:
    ext = Path(filename).suffix.lower()
    mapping = {
        ".mp3": "audio/mpeg",
        ".ogg": "audio/ogg",
        ".wav": "audio/wav",
        ".flac": "audio/flac",
        ".m4a": "audio/mp4",
    }
    return mapping.get(ext, "application/octet-stream")


@app.get("/stream/{track_id}")
def stream_track(
    track_id: str,
    request: Request,
    range_header: str | None = Header(default=None, alias="Range"),
) -> Response:
    with get_db_connection() as conn:
        row = conn.execute(
            "SELECT id, title, artist, filename FROM tracks WHERE id = ?",
            (track_id,),
        ).fetchone()

    if not row:
        raise HTTPException(status_code=404, detail="Track not found")

    audio_path = (MEDIA_DIR / row["filename"]).resolve()
    media_root = MEDIA_DIR.resolve()
    if media_root not in audio_path.parents or not audio_path.is_file():
        raise HTTPException(status_code=404, detail="Audio file missing on disk")

    file_size = audio_path.stat().st_size
    media_type = guess_media_type(row["filename"])
    base_headers = {
        "Accept-Ranges": "bytes",
        "Content-Type": media_type,
    }

    if not range_header:
        return StreamingResponse(
            iter_file_range(audio_path, 0, max(file_size - 1, 0)),
            status_code=200,
            headers={**base_headers, "Content-Length": str(file_size)},
        )

    if not range_header.startswith("bytes="):
        raise HTTPException(status_code=416, detail="Invalid Range unit")

    spec = range_header.removeprefix("bytes=").strip()
    if "," in spec:
        raise HTTPException(status_code=416, detail="Multiple byte ranges not supported")

    start_str, _, end_str = spec.partition("-")
    if not start_str and not end_str:
        raise HTTPException(status_code=416, detail="Malformed Range header")

    if not start_str:
        # Suffix range: bytes=-N (last N bytes)
        suffix_len = int(end_str)
        if suffix_len <= 0:
            raise HTTPException(status_code=416, detail="Invalid suffix range")
        start = max(file_size - suffix_len, 0)
        end = file_size - 1
    else:
        start = int(start_str)
        end = int(end_str) if end_str else file_size - 1

    if file_size == 0 or start < 0 or start > end or end >= file_size:
        return Response(
            status_code=416,
            headers={"Content-Range": f"bytes */{file_size}"},
        )

    content_length = end - start + 1
    headers = {
        **base_headers,
        "Content-Range": f"bytes {start}-{end}/{file_size}",
        "Content-Length": str(content_length),
    }
    return StreamingResponse(
        iter_file_range(audio_path, start, end),
        status_code=206,
        headers=headers,
    )