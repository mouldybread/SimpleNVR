#!/usr/bin/env python3
"""Connect to the SimpleNVR ESPHome server with aioesphomeapi, the library Home
Assistant uses, and check what it sees. Prints ESPHOME_INTEROP_OK only if every
check passed."""
import asyncio
import sys

from aioesphomeapi import APIClient

EXPECTED_ESPHOME_VERSION = "2026.11.3"


async def run(host: str, port: int, name: str, mac: str) -> None:
    client = APIClient(host, port, None, expected_name=name)
    await asyncio.wait_for(client.connect(login=True), 15)
    try:
        info = await asyncio.wait_for(client.device_info(), 10)
        print(f"api_version={client.api_version}")
        print(f"device_info name={info.name} mac={info.mac_address} esphome_version={info.esphome_version}")
        assert info.name == name, info.name
        assert info.mac_address.upper() == mac.upper(), info.mac_address
        assert info.esphome_version == EXPECTED_ESPHOME_VERSION, info.esphome_version
        assert not info.api_encryption_supported
        entities, services = await asyncio.wait_for(client.list_entities_services(), 10)
        assert list(entities) == [], entities
        assert list(services) == [], services
        result = client.subscribe_states(lambda state: None)
        if asyncio.iscoroutine(result):
            await result
    finally:
        await client.disconnect()
    print("ESPHOME_INTEROP_OK")


if __name__ == "__main__":
    if len(sys.argv) != 5:
        sys.exit("usage: esphome_interop_client.py HOST PORT NAME MAC")
    asyncio.run(run(sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4]))
