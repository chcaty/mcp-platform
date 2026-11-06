"""Reference helper for reading MCP Platform user context from request metadata.

Copy this file into a Python MCP package that needs the authenticated user. The
helper deliberately has no dependency on a particular MCP SDK and does not
perform authentication. The Gateway attaches the identity resolved by the
configured authentication mode to the downstream request.
"""

from collections.abc import Mapping
from dataclasses import dataclass
from typing import Any


USER_CONTEXT_KEY = "com.mcp-platform/user-context"
REQUEST_ID_KEY = "com.mcp-platform/request-id"


@dataclass(frozen=True, slots=True)
class PlatformUser:
    """Normalized identity asserted by MCP Platform."""

    subject: str
    username: str | None
    email: str | None
    tenant_id: str | None
    wecom_department_ids: tuple[int, ...]
    department_id: int | None
    department_name: str | None
    groups: tuple[str, ...]
    roles: tuple[str, ...]
    issuer: str | None
    audience: tuple[str, ...]
    expires_at: float | None


def read_platform_user(meta: object) -> PlatformUser | None:
    """Return the asserted user, or None when platform metadata is absent."""

    value = _metadata_value(meta, USER_CONTEXT_KEY)
    if not isinstance(value, Mapping):
        return None

    subject = value.get("subject")
    if not isinstance(subject, str) or not subject:
        return None

    return PlatformUser(
        subject=subject,
        username=_optional_string(value.get("username")),
        email=_optional_string(value.get("email")),
        tenant_id=_optional_string(value.get("tenantId")),
        wecom_department_ids=_integer_tuple(value.get("wecom_department_ids")),
        department_id=_optional_integer(value.get("departmentId")),
        department_name=_optional_string(value.get("departmentName")),
        groups=_string_tuple(value.get("groups")),
        roles=_string_tuple(value.get("roles")),
        issuer=_optional_string(value.get("issuer")),
        audience=_string_tuple(value.get("audience")),
        expires_at=_optional_number(value.get("expiresAt")),
    )


def get_current_user(ctx: Any) -> PlatformUser | None:
    """Return the authenticated user from an MCP request context.

    This is a copyable reference helper, not an MCP Platform SDK API.
    """

    request_context = getattr(ctx, "request_context", ctx)
    return read_platform_user(getattr(request_context, "meta", None))


def read_request_id(meta: object) -> str | None:
    """Return the platform request ID for log and audit correlation."""

    return _optional_string(_metadata_value(meta, REQUEST_ID_KEY))


def _metadata_value(meta: object, key: str) -> Any:
    # SDK 2 exposes a mapping. SDK 1 stores extension keys in Pydantic extras.
    entries = meta if isinstance(meta, Mapping) else getattr(meta, "model_extra", None)
    return entries.get(key) if isinstance(entries, Mapping) else None


def _optional_string(value: Any) -> str | None:
    return value if isinstance(value, str) and value else None


def _optional_number(value: Any) -> float | None:
    return value if isinstance(value, (int, float)) and not isinstance(value, bool) else None


def _string_tuple(value: Any) -> tuple[str, ...]:
    if not isinstance(value, (list, tuple)):
        return ()
    return tuple(item for item in value if isinstance(item, str))


def _integer_tuple(value: Any) -> tuple[int, ...]:
    if not isinstance(value, (list, tuple)):
        return ()
    return tuple(item for item in value if isinstance(item, int) and not isinstance(item, bool) and item >= 0)


def _optional_integer(value: Any) -> int | None:
    return value if isinstance(value, int) and not isinstance(value, bool) and value >= 0 else None
