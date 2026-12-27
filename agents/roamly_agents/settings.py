from typing import Literal

from pydantic import model_validator
from pydantic_settings import BaseSettings

DEFAULT_MODELS = {"google": "gemini-3.8-flash", "groq": "openai/gpt-oss-120b"}
# A lighter model on the same Google key, for when the main one is busy.
GOOGLE_BACKUP = "gemini-3.5-flash-lite"


class Settings(BaseSettings):
    agent_token: str
    agent_database_url: str
    tools_url: str = "http://localhost:8090/mcp"
    tools_token: str
    # "sample" plans with fixed rules and needs no key. It is for trying the app, not for real trips.
    model_provider: Literal["sample", "google", "groq"] = "sample"
    model_name: str = ""
    # Used when the main model fails. Empty means the lighter Gemini model for Google, and no backup for Groq.
    fallback_provider: Literal["", "none", "google", "groq"] = ""
    fallback_model_name: str = ""
    google_api_key: str = ""
    groq_api_key: str = ""
    max_model_calls: int = 30
    run_timeout_seconds: int = 240

    @model_validator(mode="after")
    def check_model(self) -> "Settings":
        if self.fallback_provider == "" and self.model_provider == "google":
            self.fallback_provider = "google"
        if self.fallback_provider in ("google", "groq") and self.model_provider == "sample":
            raise ValueError("FALLBACK_PROVIDER needs MODEL_PROVIDER to be google or groq")
        self.model_name = self.model_name or DEFAULT_MODELS.get(self.model_provider, "")
        if not self.fallback_model_name:
            backup = DEFAULT_MODELS.get(self.fallback_provider, "")
            if self.fallback_provider == "google" and self.model_name != GOOGLE_BACKUP:
                backup = GOOGLE_BACKUP
            self.fallback_model_name = backup
        for setting, provider in (
            ("MODEL_PROVIDER", self.model_provider),
            ("FALLBACK_PROVIDER", self.fallback_provider),
        ):
            if provider == "google" and not self.google_api_key:
                raise ValueError(f"GOOGLE_API_KEY is required when {setting} is google")
            if provider == "groq" and not self.groq_api_key:
                raise ValueError(f"GROQ_API_KEY is required when {setting} is groq")
        return self
