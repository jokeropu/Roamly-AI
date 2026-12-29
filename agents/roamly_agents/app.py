"""Private HTTP service. Only the Go backend calls it."""

import json
import logging
import secrets
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from typing import Annotated
from uuid import UUID

from fastapi import Depends, FastAPI, Header, HTTPException, Request
from fastapi.responses import StreamingResponse
from langgraph.checkpoint.postgres.aio import AsyncPostgresSaver
from psycopg.rows import dict_row
from psycopg_pool import AsyncConnectionPool

from .brain import make_brain
from .graph import build_graph
from .runner import Execute, execute
from .settings import Settings
from .toolbox import MCPToolbox
from .tracing import span, start

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
logging.getLogger("httpx").setLevel(logging.WARNING)


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    settings = Settings()  # type: ignore[call-arg]
    send_traces = start()
    async with AsyncConnectionPool(
        settings.agent_database_url,
        # Nothing stays open while nobody plans a trip, so that a free database can sleep.
        min_size=0,
        max_size=10,
        max_idle=60,
        check=AsyncConnectionPool.check_connection,
        open=False,
        kwargs={
            "autocommit": True,
            "prepare_threshold": 0,
            "row_factory": dict_row,
            "options": "-c search_path=agent",
        },
    ) as pool:
        saver = AsyncPostgresSaver(pool)  # type: ignore[arg-type]
        await saver.setup()
        app.state.settings = settings
        app.state.pool = pool
        tools = MCPToolbox(settings.tools_url, settings.tools_token)
        app.state.graph = build_graph(make_brain(settings), tools, settings.max_model_calls, saver)
        yield
    send_traces()


app = FastAPI(lifespan=lifespan, docs_url=None, redoc_url=None, openapi_url=None)


def authorised(request: Request, authorization: Annotated[str, Header()] = "") -> None:
    want = f"Bearer {request.app.state.settings.agent_token}"
    if not secrets.compare_digest(authorization.encode(), want.encode()):
        raise HTTPException(401)


@app.get("/healthz")
async def healthz(request: Request) -> dict[str, str]:
    async with request.app.state.pool.connection() as conn:
        await conn.execute("SELECT 1")
    return {"status": "ok"}


@app.delete("/internal/runs/{run_id}", dependencies=[Depends(authorised)], status_code=204)
async def forget(run_id: UUID, request: Request) -> None:
    await request.app.state.graph.checkpointer.adelete_thread(str(run_id))


@app.post("/internal/runs/{run_id}/execute", dependencies=[Depends(authorised)])
async def run(run_id: UUID, body: Execute, request: Request) -> StreamingResponse:
    async def lines() -> AsyncIterator[str]:
        state = request.app.state
        with span("agents", request.headers):
            async for event in execute(state.graph, str(run_id), body, state.settings.run_timeout_seconds):
                yield json.dumps(event, ensure_ascii=False) + "\n"

    return StreamingResponse(lines(), media_type="application/x-ndjson")
