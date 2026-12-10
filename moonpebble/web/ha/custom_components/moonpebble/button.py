"""Moonpebble buttons: import recorder history, refresh."""
from __future__ import annotations

import aiohttp

from homeassistant.components.button import ButtonEntity
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .entity import MoonpebbleEntity, setup_platform


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry, async_add_entities: AddEntitiesCallback) -> None:
    setup_platform(hass, entry, async_add_entities, "button", MoonpebbleButton)


class MoonpebbleButton(MoonpebbleEntity, ButtonEntity):
    async def async_press(self) -> None:
        try:
            await self.hub.press(self.key)
        except (aiohttp.ClientError, TimeoutError) as err:
            raise HomeAssistantError(f"Moonpebble did not answer: {err}") from err
