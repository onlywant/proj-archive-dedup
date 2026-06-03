from functools import lru_cache
from pathlib import Path

from pydantic import Field
from pydantic_settings import BaseSettings, SettingsConfigDict


ROOT_DIR = Path(__file__).resolve().parents[3]


class Settings(BaseSettings):
    app_name: str = "政府科研项目查重与归档平台"
    api_v1_prefix: str = "/api/v1"
    app_env: str = Field(default="dev", alias="APP_ENV")
    app_debug: bool = Field(default=True, alias="APP_DEBUG")
    database_url: str = Field(
        default="sqlite+pysqlite:///./data/dev.db",
        alias="DATABASE_URL",
    )
    archive_rule_seed_path: Path = Field(
        default=ROOT_DIR / "config" / "archive_rules.json",
        alias="ARCHIVE_RULE_SEED_PATH",
    )
    default_admin_username: str = Field(default="admin", alias="DEFAULT_ADMIN_USERNAME")
    default_user_username: str = Field(default="user", alias="DEFAULT_USER_USERNAME")
    duplicate_top_k: int = Field(default=10, alias="DUPLICATE_TOP_K")
    duplicate_candidate_threshold: float = Field(
        default=0.15,
        alias="DUPLICATE_CANDIDATE_THRESHOLD",
    )
    duplicate_paragraph_threshold: float = Field(
        default=0.55,
        alias="DUPLICATE_PARAGRAPH_THRESHOLD",
    )
    data_dir_env: Path | None = Field(default=None, alias="DATA_DIR")
    upload_dir_env: Path | None = Field(default=None, alias="UPLOAD_DIR")
    report_dir_env: Path | None = Field(default=None, alias="REPORT_DIR")

    model_config = SettingsConfigDict(
        env_file=".env",
        env_file_encoding="utf-8",
        extra="ignore",
        populate_by_name=True,
    )

    @property
    def data_dir(self) -> Path:
        return self.data_dir_env or (ROOT_DIR / "data")

    @property
    def upload_dir(self) -> Path:
        return self.upload_dir_env or (self.data_dir / "uploads")

    @property
    def report_dir(self) -> Path:
        return self.report_dir_env or (self.data_dir / "reports")


@lru_cache
def get_settings() -> Settings:
    return Settings()
