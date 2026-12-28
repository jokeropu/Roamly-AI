"""Connection to the Go travel tool server over MCP."""

import json
import logging
from typing import Any, Protocol

from langchain_mcp_adapters.client import MultiServerMCPClient

from .tracing import span, tool_client

log = logging.getLogger(__name__)


class Toolbox(Protocol):
    async def call(self, tool: str, args: dict[str, Any]) -> dict[str, Any]: ...


class MCPToolbox:
    def __init__(self, url: str, token: str) -> None:
        self._client = MultiServerMCPClient(
            {
                "travel": {
                    "transport": "streamable_http",
                    "url": url,
                    "httpx_client_factory": tool_client,
                    "headers": {"Authorization": f"Bearer {token}"},
                }
            }
        )

    async def call(self, tool: str, args: dict[str, Any]) -> dict[str, Any]:
        """Call one tool. A failure becomes an "unavailable" result, so one agent cannot stop the others."""
        with span(f"call {tool}") as step:
            result = await self._call(tool, args)
            step.set_attribute("roamly.status", str(result.get("status", "")))
            return result

    async def _call(self, tool: str, args: dict[str, Any]) -> dict[str, Any]:
        try:
            async with self._client.session("travel") as session:
                res = await session.call_tool(tool, args)
            text = "".join(c.text for c in res.content if c.type == "text")
            if res.isError:
                raise RuntimeError(text[:300])
            return json.loads(text) | {"tool": tool}
        except Exception as e:
            log.warning("tool %s failed: %s", tool, type(e).__name__, exc_info=True)
            return {
                "tool": tool,
                "status": "unavailable",
                "reason": "the travel data service could not be reached",
                "source": "Roamly",
                "sample": False,
                "checked_at": "",
                "items": [],
            }
