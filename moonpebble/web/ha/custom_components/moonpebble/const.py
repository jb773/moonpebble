"""Constants for the Moonpebble integration."""

DOMAIN = "moonpebble"
CONF_URL = "url"

PLATFORMS = ["sensor", "binary_sensor", "button", "device_tracker"]

# How long one request to Moonpebble may wait for news (seconds). Moonpebble answers sooner when something changes.
LONG_POLL = 25
