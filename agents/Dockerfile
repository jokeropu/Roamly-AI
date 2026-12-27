FROM python:3.13-slim
RUN pip install --no-cache-dir uv==0.11.32
WORKDIR /app
ENV UV_COMPILE_BYTECODE=1 UV_LINK_MODE=copy
COPY pyproject.toml uv.lock ./
RUN uv sync --frozen --no-dev --no-install-project
COPY roamly_agents ./roamly_agents
RUN uv sync --frozen --no-dev && useradd --system roamly
USER roamly
CMD ["/app/.venv/bin/uvicorn", "roamly_agents.app:app", "--host", "0.0.0.0", "--port", "8000", "--no-access-log"]
