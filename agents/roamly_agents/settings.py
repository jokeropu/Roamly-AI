from typing import Literal

from pydantic import model_validator
from pydantic_settings import BaseSettings


class Settings(BaseSettings):
    agent_token: str
    agent_database_url: str
    tools_url: str = "http://localhost:8090/mcp"
    tools_token: str
    # "sample" plans with fixed rules and needs no key. It is for trying the app, not for real trips.
    model_provider: Literal["sample", "google", "groq"] = "sample"
    model_name: str = ""
    google_api_key: str = ""
    groq_api_key: str = ""
    max_model_calls: int = 20
    run_timeout_seconds: int = 240

    @model_validator(mode="after")
    def check_model(self) -> "Settings":
        if self.model_provider != "sample" and not self.model_name:
            self.model_name = {"google": "gemini-3.8-flash", "groq": "openai/gpt-oss-120b"}[self.model_provider]
        if self.model_provider == "google" and not self.google_api_key:
            raise ValueError("GOOGLE_API_KEY is required when MODEL_PROVIDER is google")
        if self.model_provider == "groq" and not self.groq_api_key:
            raise ValueError("GROQ_API_KEY is required when MODEL_PROVIDER is groq")
        return self
