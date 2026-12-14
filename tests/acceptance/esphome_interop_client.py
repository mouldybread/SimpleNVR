#!/usr/bin/env python3
"""Connect to the SimpleNVR ESPHome server with aioesphomeapi, the library Home
Assistant uses, with the pre-shared key, and check what it sees: the device, every
entity, every state, a switch command, the cooldown after it, a command that fails, a
state that is missing, and the server closing the connection when the entity list
changes. Then check that a wrong key and a client without encryption are refused the
way Home Assistant needs. Prints ESPHOME_INTEROP_OK only if every check passed.

The entities and values are those of internal/esphome/interop/server/fake_backend.go."""
import asyncio
import sys

from aioesphomeapi import (
    APIClient,
    BinarySensorInfo,
    SensorInfo,
    SensorStateClass,
    SwitchInfo,
    TextSensorInfo,
)

EXPECTED_ESPHOME_VERSION = "2026.11.3"
# A well-formed key that is not the server's.
WRONG_KEY = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="


def fnv1(text: str) -> int:
    """The 32-bit FNV-1 hash ESPHome uses for entity keys."""
    h = 2166136261
    for b in text.encode():
        h = (h * 16777619) & 0xFFFFFFFF
        h ^= b
    return h


def chain_names(err: BaseException) -> list:
    """The class names of an error and of everything it was raised from."""
    names = []
    seen = set()
    while err is not None and id(err) not in seen:
        seen.add(id(err))
        names.append(type(err).__name__)
        err = err.__cause__ or err.__context__
    return names


async def maybe_await(result) -> None:
    if asyncio.iscoroutine(result):
        await result


async def wait_for(predicate, what: str, timeout: float = 10.0) -> None:
    loop = asyncio.get_running_loop()
    end = loop.time() + timeout
    while loop.time() < end:
        if predicate():
            return
        await asyncio.sleep(0.05)
    raise AssertionError(f"timed out waiting for {what}")


async def expect_refused(client: APIClient, class_name: str, what: str) -> None:
    try:
        await asyncio.wait_for(client.connect(login=True), 15)
    except Exception as err:  # noqa: BLE001 - the class is checked below
        names = chain_names(err)
        assert class_name in names, f"{what}: expected {class_name}, got {names}: {err}"
        print(f"{what}: refused with {class_name}")
        return
    await client.disconnect()
    raise AssertionError(f"{what}: the server accepted the connection")


async def run(host: str, port: int, name: str, mac: str, key: str) -> None:
    client = APIClient(host, port, None, noise_psk=key, expected_name=name)
    stopped = asyncio.Event()

    async def on_stop(expected_disconnect: bool) -> None:
        stopped.set()

    await asyncio.wait_for(client.connect(on_stop=on_stop, login=True), 15)
    try:
        info = await asyncio.wait_for(client.device_info(), 10)
        print(f"api_version={client.api_version}")
        print(f"device_info name={info.name} mac={info.mac_address} esphome_version={info.esphome_version}")
        assert info.name == name, info.name
        assert info.mac_address.upper() == mac.upper(), info.mac_address
        assert info.esphome_version == EXPECTED_ESPHOME_VERSION, info.esphome_version
        assert info.api_encryption_supported

        entities, services = await asyncio.wait_for(client.list_entities_services(), 10)
        assert list(services) == [], services
        by_name = {e.name: e for e in entities}
        assert len(entities) == 6 and len(by_name) == 6, [e.name for e in entities]
        expected = [
            ("Disk used", SensorInfo, "disk_used"),
            ("No reading", SensorInfo, "no_reading"),
            ("Started at", TextSensorInfo, "started_at"),
            ("Recording problem", BinarySensorInfo, "camera_a_problem"),
            ("Camera A recording", SwitchInfo, "camera_a_recording"),
            ("Camera B recording", SwitchInfo, "camera_b_recording"),
        ]
        keys = {}
        for entity_name, cls, object_id in expected:
            entity = by_name[entity_name]
            assert isinstance(entity, cls), (entity_name, type(entity))
            assert entity.key == fnv1(object_id), (entity_name, entity.key, fnv1(object_id))
            keys[object_id] = entity.key
        disk = by_name["Disk used"]
        assert disk.unit_of_measurement == "%", disk.unit_of_measurement
        assert disk.accuracy_decimals == 1, disk.accuracy_decimals
        assert disk.state_class == SensorStateClass.MEASUREMENT, disk.state_class
        assert by_name["No reading"].unit_of_measurement == "V"
        assert by_name["Started at"].device_class == "timestamp", by_name["Started at"].device_class
        assert by_name["Recording problem"].device_class == "problem"
        print("entities ok")

        states = {}
        counts = {}

        def on_state(state) -> None:
            states[state.key] = state
            counts[state.key] = counts.get(state.key, 0) + 1

        await maybe_await(client.subscribe_states(on_state))
        await wait_for(lambda: len(states) == 6, "the first state of every entity")

        disk_state = states[keys["disk_used"]]
        assert disk_state.state == 42.5 and not disk_state.missing_state, disk_state
        assert states[keys["no_reading"]].missing_state, states[keys["no_reading"]]
        text_state = states[keys["started_at"]]
        assert text_state.state == "2026-12-15T00:00:00+00:00" and not text_state.missing_state, text_state
        problem_state = states[keys["camera_a_problem"]]
        assert problem_state.state is False and not problem_state.missing_state, problem_state
        assert states[keys["camera_a_recording"]].state is False
        assert states[keys["camera_b_recording"]].state is False
        assert not stopped.is_set()
        print("initial states ok")

        key_a, key_b = keys["camera_a_recording"], keys["camera_b_recording"]
        await maybe_await(client.switch_command(key_a, True))
        await wait_for(lambda: states[key_a].state is True, "camera A to report on")
        await wait_for(lambda: states[keys["disk_used"]].state == 43.5, "the changed disk_used to be pushed")
        print("switch command and pushed change ok")

        # Inside the cooldown a command is ignored and the real state is sent again.
        await maybe_await(client.switch_command(key_a, False))
        await asyncio.sleep(0.4)
        assert states[key_a].state is True, states[key_a]
        await asyncio.sleep(1.2)
        await maybe_await(client.switch_command(key_a, False))
        await wait_for(lambda: states[key_a].state is False, "camera A to report off after the cooldown")
        assert not stopped.is_set(), "the connection was closed although the entity list did not change"
        print("cooldown ok")

        # A command that fails must report the real state, not the one asked for. It
        # also adds camera D to the list, so the server then closes this connection.
        before = counts[key_b]
        await maybe_await(client.switch_command(key_b, True))
        await wait_for(lambda: counts[key_b] > before, "camera B to report its state")
        assert states[key_b].state is False, states[key_b]
        await wait_for(lambda: states[keys["camera_a_problem"]].state is True, "the problem sensor to turn on")
        print("failed command ok")

        await asyncio.wait_for(stopped.wait(), 10)
        print("the changed entity list closed the connection")
    finally:
        await client.disconnect()

    client2 = APIClient(host, port, None, noise_psk=key, expected_name=name)
    await asyncio.wait_for(client2.connect(login=True), 15)
    try:
        entities2, _ = await asyncio.wait_for(client2.list_entities_services(), 10)
    finally:
        await client2.disconnect()
    by_name2 = {e.name: e for e in entities2}
    assert len(entities2) == 7 and "Camera D recording" in by_name2, [e.name for e in entities2]
    assert by_name2["Camera D recording"].key == fnv1("camera_d_recording")
    print("a new connection reads the new list")

    # Home Assistant tells the user the key is wrong when the library reports this.
    await expect_refused(
        APIClient(host, port, None, noise_psk=WRONG_KEY, expected_name=name),
        "InvalidEncryptionKeyAPIError",
        "a wrong key",
    )
    # And it asks for a key when a client without one is turned away.
    await expect_refused(
        APIClient(host, port, None, expected_name=name),
        "RequiresEncryptionAPIError",
        "a client without encryption",
    )
    print("ESPHOME_INTEROP_OK")


if __name__ == "__main__":
    if len(sys.argv) != 6:
        sys.exit("usage: esphome_interop_client.py HOST PORT NAME MAC KEY")
    asyncio.run(run(sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4], sys.argv[5]))
