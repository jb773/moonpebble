"""Moonpebble device trackers: where a vehicle is (or was left)."""
from __future__ import annotations

from homeassistant.components.device_tracker import SourceType, TrackerEntity
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .entity import MoonpebbleEntity, setup_platform


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry, async_add_entities: AddEntitiesCallback) -> None:
    setup_platform(hass, entry, async_add_entities, "device_tracker", MoonpebbleTracker)


class MoonpebbleTracker(MoonpebbleEntity, TrackerEntity):
    """Home Assistant places it (home, not_home or a zone) from the coordinates."""

    _reserved = frozenset({"latitude", "longitude", "gps_accuracy", "source_type"})

    def _attr(self, name: str):
        return (self.data.get("attributes") or {}).get(name)

    @property
    def source_type(self) -> SourceType:
        return SourceType.GPS

    @property
    def latitude(self) -> float | None:
        return self._attr("latitude")

    @property
    def longitude(self) -> float | None:
        return self._attr("longitude")

    @property
    def location_accuracy(self) -> float:
        return self._attr("gps_accuracy") or 0
