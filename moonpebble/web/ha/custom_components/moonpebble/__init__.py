"""Moonpebble: location history, as devices and entities in Home Assistant.

Moonpebble (the app) works out where people are and what they did; this integration only mirrors what it publishes.
It asks Moonpebble for its entities with a long poll, so a change shows up within a moment, and creates devices and
entities (with unique ids) for them. Nothing is configured here: people, vehicles and sensors come from Moonpebble.
"""
from __future__ import annotations

import asyncio
import logging
from typing import Any

import aiohttp

from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant, callback
from homeassistant.exceptions import ConfigEntryNotReady
from homeassistant.helpers import device_registry as dr
from homeassistant.helpers import entity_registry as er
from homeassistant.helpers.aiohttp_client import async_get_clientsession
from homeassistant.helpers.dispatcher import async_dispatcher_send

from .const import CONF_URL, DOMAIN, LONG_POLL, PLATFORMS

_LOGGER = logging.getLogger(__name__)

HUB_DEVICE = "moonpebble"


class MoonpebbleHub:
    """Keeps the list of Moonpebble's entities current and owns their devices."""

    def __init__(self, hass: HomeAssistant, entry: ConfigEntry) -> None:
        self.hass = hass
        self.entry = entry
        self.url: str = entry.data[CONF_URL].rstrip("/")
        self.session = async_get_clientsession(hass)
        self.entities: dict[str, dict[str, Any]] = {}
        self.rev = 0
        self.version = ""
        self.available = False
        self.signal = f"{DOMAIN}_{entry.entry_id}_state"
        self.signal_new = f"{DOMAIN}_{entry.entry_id}_new"

    # ---------------------------------------------------------------- talking to Moonpebble

    async def fetch(self, wait: int = 0) -> dict[str, Any]:
        params = {"rev": self.rev, "wait": wait} if wait and self.rev else {}
        async with self.session.get(
            f"{self.url}/api/integration/entities",
            params=params,
            timeout=aiohttp.ClientTimeout(total=wait + 20),
        ) as resp:
            resp.raise_for_status()
            return await resp.json()

    async def press(self, key: str) -> None:
        async with self.session.post(
            f"{self.url}/api/integration/press/{key}", timeout=aiohttp.ClientTimeout(total=20)
        ) as resp:
            resp.raise_for_status()

    async def run(self) -> None:
        """Follow Moonpebble until the entry is unloaded."""
        delay = 5
        while True:
            try:
                data = await self.fetch(LONG_POLL)
            except asyncio.CancelledError:
                raise
            except (aiohttp.ClientError, TimeoutError, ValueError) as err:
                if self.available:
                    _LOGGER.warning("Lost Moonpebble at %s: %s", self.url, err)
                    self.available = False
                    async_dispatcher_send(self.hass, self.signal)
                await asyncio.sleep(delay)
                delay = min(delay * 2, 60)
                continue
            delay = 5
            if not self.available:
                _LOGGER.info("Moonpebble is reachable at %s", self.url)
            self.apply(data)

    # ---------------------------------------------------------------- following its entities

    @callback
    def apply(self, data: dict[str, Any]) -> None:
        old = self.entities
        new = {e["key"]: e for e in data.get("entities", [])}
        self.entities = new
        self.rev = data.get("rev", self.rev)
        self.version = data.get("version", self.version)
        was_available = self.available
        self.available = True
        self._ensure_devices()
        added = [k for k in new if k not in old]
        if added:
            self._prepare(added)
        gone = [old[k] for k in old if k not in new]
        if gone:
            self._remove(gone)
        if added or gone:
            async_dispatcher_send(self.hass, self.signal_new)
        if added or gone or not was_available or any(new[k] != old.get(k) for k in new):
            async_dispatcher_send(self.hass, self.signal)

    def _ensure_devices(self) -> None:
        """One device per person, vehicle and the hub; renamed when Moonpebble says so."""
        dev_reg = dr.async_get(self.hass)
        devices: dict[str, dict[str, Any]] = {}
        for e in self.entities.values():
            devices.setdefault(e["device_id"], e)
        # The hub first: the others hang from it.
        for did in sorted(devices, key=lambda d: d != HUB_DEVICE):
            e = devices[did]
            kwargs: dict[str, Any] = {}
            if e.get("via_device") and dev_reg.async_get_device(identifiers={(DOMAIN, e["via_device"])}):
                kwargs["via_device"] = (DOMAIN, e["via_device"])
            dev_reg.async_get_or_create(
                config_entry_id=self.entry.entry_id,
                identifiers={(DOMAIN, did)},
                name=e["device_name"],
                manufacturer="Moonpebble",
                model="Location history",
                sw_version=self.version or None,
                **kwargs,
            )

    def device_id(self, did: str) -> str | None:
        dev = dr.async_get(self.hass).async_get_device(identifiers={(DOMAIN, did)})
        return dev.id if dev else None

    def _prepare(self, keys: list[str]) -> None:
        """Give new entities their registry entry with the entity id Moonpebble chose (moonpebble_<name>_<what>).

        Entities an earlier Moonpebble made through MQTT are moved over (keeping their history, name and area),
        and the MQTT discovery messages that made them are cleared.
        """
        ent_reg = er.async_get(self.hass)
        migrated: list[dict[str, Any]] = []
        for key in keys:
            e = self.entities[key]
            uid = f"moonpebble_{key}"
            device_id = self.device_id(e["device_id"])
            old = ent_reg.async_get_entity_id(e["component"], "mqtt", uid)
            if old:
                try:
                    ent_reg.async_update_entity_platform(
                        old, DOMAIN, new_unique_id=uid, new_config_entry_id=self.entry.entry_id, new_device_id=device_id
                    )
                except ValueError:
                    # Still alive in MQTT: let go of it, the entity id is ours.
                    ent_reg.async_remove(old)
                migrated.append(e)
            if ent_reg.async_get_entity_id(e["component"], DOMAIN, uid):
                continue
            try:
                ent_reg.async_get_or_create(
                    e["component"],
                    DOMAIN,
                    uid,
                    config_entry=self.entry,
                    device_id=device_id,
                    suggested_object_id=e["object_id"],
                )
            except TypeError:  # an older / newer Home Assistant without that argument
                pass
        if migrated:
            self.hass.async_create_task(self._clear_mqtt(migrated))
            self._drop_empty_mqtt_devices()

    async def _clear_mqtt(self, entities: list[dict[str, Any]]) -> None:
        """Remove what the old MQTT publisher left retained on the broker."""
        if not self.hass.config_entries.async_entries("mqtt"):
            return
        try:
            from homeassistant.components import mqtt

            for e in entities:
                for topic in (
                    f"homeassistant/{e['component']}/moonpebble/{e['key']}/config",
                    f"moonpebble/{e['key']}/state",
                    f"moonpebble/{e['key']}/attributes",
                ):
                    await mqtt.async_publish(self.hass, topic, "", 0, True)
        except Exception as err:  # noqa: BLE001 - tidying up must never stop the integration
            _LOGGER.debug("Could not clear old MQTT topics: %s", err)

    def _drop_empty_mqtt_devices(self) -> None:
        dev_reg = dr.async_get(self.hass)
        ent_reg = er.async_get(self.hass)
        for dev in list(dev_reg.devices.values()):
            if any(i[0] == "mqtt" and str(i[1]).startswith("moonpebble") for i in dev.identifiers) and not er.async_entries_for_device(
                ent_reg, dev.id, include_disabled_entities=True
            ):
                dev_reg.async_remove_device(dev.id)

    def _remove(self, gone: list[dict[str, Any]]) -> None:
        """A person or vehicle deleted in Moonpebble: its entities and device go too."""
        ent_reg = er.async_get(self.hass)
        dev_reg = dr.async_get(self.hass)
        for e in gone:
            eid = ent_reg.async_get_entity_id(e["component"], DOMAIN, f"moonpebble_{e['key']}")
            if eid:
                ent_reg.async_remove(eid)
        for did in {e["device_id"] for e in gone}:
            dev = dev_reg.async_get_device(identifiers={(DOMAIN, did)})
            if dev and not er.async_entries_for_device(ent_reg, dev.id, include_disabled_entities=True):
                dev_reg.async_remove_device(dev.id)


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry) -> bool:
    hub = MoonpebbleHub(hass, entry)
    try:
        data = await hub.fetch()
    except (aiohttp.ClientError, TimeoutError, ValueError) as err:
        raise ConfigEntryNotReady(f"Moonpebble is not reachable at {hub.url}: {err}") from err
    hub.apply(data)
    hass.data.setdefault(DOMAIN, {})[entry.entry_id] = hub
    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
    entry.async_create_background_task(hass, hub.run(), f"{DOMAIN} follow {hub.url}")
    return True


async def async_unload_entry(hass: HomeAssistant, entry: ConfigEntry) -> bool:
    ok = await hass.config_entries.async_unload_platforms(entry, PLATFORMS)
    if ok:
        hass.data[DOMAIN].pop(entry.entry_id, None)
    return ok
