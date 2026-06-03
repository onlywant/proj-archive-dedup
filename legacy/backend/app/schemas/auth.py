from pydantic import BaseModel, Field


class LoginRequest(BaseModel):
    username: str
    password: str


class RegisterRequest(BaseModel):
    username: str = Field(min_length=3, max_length=64)
    display_name: str = Field(min_length=1, max_length=128)
    password: str = Field(min_length=6, max_length=128)


class ChangePasswordRequest(BaseModel):
    old_password: str
    new_password: str = Field(min_length=6, max_length=128)


class AuthUserRead(BaseModel):
    username: str
    display_name: str
    role_code: str
    role_name: str
    force_password_reset: bool = False


class LoginResponse(BaseModel):
    user: AuthUserRead


class BootstrapStatusRead(BaseModel):
    needs_admin_init: bool
    admin_username: str


class BootstrapAdminRequest(BaseModel):
    username: str = Field(min_length=3, max_length=64)
    display_name: str = Field(min_length=1, max_length=128)
    password: str = Field(min_length=6, max_length=128)
