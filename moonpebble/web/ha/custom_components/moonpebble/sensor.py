"""Moonpebble sensors: places, distances, modes, vehicles, timelines."""
from __future__ import annotations

from datetime import datetime
from typing import Any

from homeassistant.components.sensor import SensorDeviceClass, SensorEntity, SensorStateClass
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity_platform import AddEntitiesCallback
from homeassistant.util import dt as dt_util

from .entity import MoonpebbleEntity, setup_platform

NUMERIC_CLASSES = {"distance", "duration"}


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry, async_add_entities: AddEntitiesCallback) -> None:
    setup_platform(hass, entry, async_add_entities, "sensor", MoonpebbleSensor)


def _number(text: str) -> int | float | None:
    try:
        return int(text)
    except ValueError:
        pass
    try:
        return float(text)
    except ValueError:
        return None


class MoonpebbleSensor(MoonpebbleEntity, SensorEntity):
    _reserved = frozenset({"last_reset"})
    # Big, and only for the dashboard cards, which read the live state: keep them out of the database.
    _unrecorded_attributes = frozenset({"entries", "route", "week", "people"})

    @property
    def device_class(self) -> SensorDeviceClass | None:
        try:
            return SensorDeviceClass(self.data["device_class"])
        except (KeyError, ValueError):
            return None

    @property
    def state_class(self) -> SensorStateClass | None:
        try:
            return SensorStateClass(self.data["state_class"])
        except (KeyError, ValueError):
            return None

    @property
    def native_unit_of_measurement(self) -> str | None:
        return self.data.get("unit")

    @property
    def suggested_display_precision(self) -> int | None:
        return self.data.get("precision")

    @property
    def options(self) -> list[str] | None:
        return self.data.get("options")

    @property
    def last_reset(self) -> datetime | None:
        if not self.data.get("last_reset"):
            return None
        raw = (self.data.get("attributes") or {}).get("last_reset")
        return dt_util.parse_datetime(raw) if raw else None

    @property
    def native_value(self) -> Any:
        text = self.state_text
        dc = self.data.get("device_class")
        if dc == "timestamp":
            return dt_util.parse_datetime(text) if text and text != "unknown" else None
        if self.data.get("state_class") or dc in NUMERIC_CLASSES:
            return _number(text)
        if text in ("", "unknown") and dc == "enum":
            return None
        return text[:255]
