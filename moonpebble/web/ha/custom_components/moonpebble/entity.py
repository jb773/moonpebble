"""What every Moonpebble entity has in common."""
from __future__ import annotations

from collections.abc import Callable
from typing import Any

from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers.device_registry import DeviceInfo
from homeassistant.helpers.dispatcher import async_dispatcher_connect
from homeassistant.helpers.entity import Entity, EntityCategory
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .const import DOMAIN


class MoonpebbleEntity(Entity):
    """An entity whose definition and state both come from Moonpebble."""

    _attr_should_poll = False
    _attr_has_entity_name = True
    _reserved: frozenset[str] = frozenset()

    def __init__(self, hub, key: str) -> None:
        self.hub = hub
        self.key = key
        self._attr_unique_id = f"moonpebble_{key}"

    @property
    def data(self) -> dict[str, Any]:
        return self.hub.entities.get(self.key) or {}

    @property
    def state_text(self) -> str:
        return str(self.data.get("state", ""))

    @property
    def available(self) -> bool:
        return self.hub.available and self.key in self.hub.entities

    @property
    def name(self) -> str | None:
        return self.data.get("name")

    @property
    def icon(self) -> str | None:
        return self.data.get("icon")

    @property
    def entity_category(self) -> EntityCategory | None:
        try:
            return EntityCategory(self.data["entity_category"])
        except (KeyError, ValueError):
            return None

    @property
    def device_info(self) -> DeviceInfo | None:
        d = self.data
        if not d:
            return None
        info = DeviceInfo(
            identifiers={(DOMAIN, d["device_id"])},
            name=d["device_name"],
            manufacturer="Moonpebble",
            model="Location history",
            sw_version=self.hub.version or None,
        )
        if d.get("via_device"):
            info["via_device"] = (DOMAIN, d["via_device"])
        return info

    @property
    def extra_state_attributes(self) -> dict[str, Any] | None:
        attrs = self.data.get("attributes") or {}
        return {k: v for k, v in attrs.items() if k not in self._reserved} or None

    async def async_added_to_hass(self) -> None:
        self.async_on_remove(async_dispatcher_connect(self.hass, self.hub.signal, self._changed))

    @callback
    def _changed(self) -> None:
        self.async_write_ha_state()


def setup_platform(
    hass: HomeAssistant,
    entry: ConfigEntry,
    async_add_entities: AddEntitiesCallback,
    component: str,
    factory: Callable[[Any, str], MoonpebbleEntity],
) -> None:
    """Add this platform's entities now and whenever Moonpebble has new ones."""
    hub = hass.data[DOMAIN][entry.entry_id]
    known: set[str] = set()

    @callback
    def add_new() -> None:
        known.intersection_update(hub.entities)
        new = [k for k, e in hub.entities.items() if e["component"] == component and k not in known]
        if new:
            known.update(new)
            async_add_entities([factory(hub, k) for k in new])

    add_new()
    entry.async_on_unload(async_dispatcher_connect(hass, hub.signal_new, add_new))
