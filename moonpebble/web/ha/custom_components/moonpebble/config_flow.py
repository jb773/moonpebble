"""Set up the Moonpebble integration: it only needs to know where Moonpebble is."""
from __future__ import annotations

import aiohttp
import voluptuous as vol

from homeassistant.config_entries import ConfigFlow, ConfigFlowResult
from homeassistant.helpers.aiohttp_client import async_get_clientsession

from .const import CONF_URL, DOMAIN


def _clean(url: str) -> str:
    url = url.strip().rstrip("/")
    if not url.startswith(("http://", "https://")):
        url = "http://" + url
    return url


class MoonpebbleConfigFlow(ConfigFlow, domain=DOMAIN):
    """One Moonpebble per Home Assistant."""

    VERSION = 1

    async def async_step_user(self, user_input: dict | None = None) -> ConfigFlowResult:
        errors: dict[str, str] = {}
        default = "http://local-moonpebble:3581"
        if user_input is not None:
            url = _clean(user_input[CONF_URL])
            default = url
            try:
                session = async_get_clientsession(self.hass)
                async with session.get(
                    f"{url}/api/integration/entities", timeout=aiohttp.ClientTimeout(total=10)
                ) as resp:
                    resp.raise_for_status()
                    data = await resp.json()
                if "entities" not in data:
                    raise ValueError("not Moonpebble")
            except (aiohttp.ClientError, TimeoutError, ValueError):
                errors["base"] = "cannot_connect"
            else:
                await self.async_set_unique_id(DOMAIN)
                self._abort_if_unique_id_configured()
                return self.async_create_entry(title="Moonpebble", data={CONF_URL: url})
        return self.async_show_form(
            step_id="user",
            data_schema=vol.Schema({vol.Required(CONF_URL, default=default): str}),
            errors=errors,
        )
