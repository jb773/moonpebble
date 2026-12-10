"""Moonpebble binary sensors: moving, in a vehicle."""
from __future__ import annotations

from homeassistant.components.binary_sensor import BinarySensorDeviceClass, BinarySensorEntity
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .entity import MoonpebbleEntity, setup_platform


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry, async_add_entities: AddEntitiesCallback) -> None:
    setup_platform(hass, entry, async_add_entities, "binary_sensor", MoonpebbleBinarySensor)


class MoonpebbleBinarySensor(MoonpebbleEntity, BinarySensorEntity):
    @property
    def device_class(self) -> BinarySensorDeviceClass | None:
        try:
            return BinarySensorDeviceClass(self.data["device_class"])
        except (KeyError, ValueError):
            return None

    @property
    def is_on(self) -> bool:
        return self.state_text == "on"
