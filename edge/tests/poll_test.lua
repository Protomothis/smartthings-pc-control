-- Poll scheduling: the interval preference and the multi-PC stagger of §6.7.
--
-- The err_kind mapping and a whole poll cycle live in client_test.lua, which
-- has the http fakes; this file is about when the polls happen.

local fields = require "device.fields"
local h = require "helpers"
local Driver = require "st.driver"
local poll = require "poll"
local emit = require "device.emit"
local rows = require "device.rows"

local T = {}

local function fake_driver()
  return Driver("test", {})
end

local function device_with(dni, prefs)
  local device = h.fake_device(prefs or {})
  device.device_network_id = dni
  device.id = "device-" .. dni
  return device
end

--- The most recent live timer with this name (a restart adds another one).
local function timer_named(driver, name)
  local found
  for _, timer in ipairs(driver.timers) do
    if timer.name == name and not timer.cancelled then
      found = timer
    end
  end
  return found
end

local function fire(driver, name)
  local timer = timer_named(driver, name)
  if not timer then
    error("no timer named " .. name, 2)
  end
  return timer.fn()
end

function T.test_interval_comes_from_the_preference()
  h.assert_equal(poll.interval({ pollInterval = "10" }), 10)
  h.assert_equal(poll.interval({ pollInterval = 300 }), 300)
  h.assert_equal(poll.interval({ pollInterval = "15" }), 15)
  h.assert_equal(poll.interval({}), 15, "the default is 15s (#194)")
  h.assert_equal(poll.interval({ pollInterval = "1" }), 15, "an absurd interval is ignored")
  h.assert_equal(poll.interval(nil), 15)
end

function T.test_offsets_are_inside_the_interval_and_deterministic()
  local dnis = {
    "pc-control-9f3c-guid", "pc-control-a1b2-guid", "pc-control-manual-68c0-1",
    "pc-control-manual-68c0-2", "pc-control-0000-1111-2222",
  }
  for _, dni in ipairs(dnis) do
    local offset = poll.offset(dni, 30)
    h.assert_true(offset >= 0 and offset < 30,
      string.format("%s -> %s is outside [0, 30)", dni, tostring(offset)))
    h.assert_equal(poll.offset(dni, 30), offset, "the same DNI always gets the same slot")
  end
end

function T.test_offsets_of_different_devices_differ()
  -- §6.7: N PCs must not all be polled in the same second.
  local seen = {}
  for _, dni in ipairs({ "pc-control-9f3c-guid", "pc-control-a1b2-guid",
    "pc-control-c3d4-guid", "pc-control-manual-68c0-1" }) do
    local offset = poll.offset(dni, 30)
    h.assert_nil(seen[offset], "two devices share the slot " .. tostring(offset))
    seen[offset] = dni
  end
end

function T.test_offsets_are_the_ones_the_hub_computes()
  -- Pinned from 64-bit (C Lua 5.3, the hub) arithmetic. The a1b2 and manual
  -- hashes have bit 31 set (0xC13B1E75, 0xC245F643), the case where fengari's
  -- 32-bit integers used to land in another slot than the hub.
  h.assert_equal(poll.offset("pc-control-9f3c-guid", 30), 2)
  h.assert_equal(poll.offset("pc-control-a1b2-guid", 30), 1)
  h.assert_equal(poll.offset("pc-control-manual-68c0-1", 30), 13)
  h.assert_equal(poll.offset("pc-control-a1b2-guid", 3600), 661)
  h.assert_equal(poll.offset("pc-control-manual-68c0-1", 3600), 3283)
end

function T.test_offset_is_zero_without_anything_to_hash()
  h.assert_equal(poll.offset(nil, 30), 0)
  h.assert_equal(poll.offset("", 30), 0)
  h.assert_equal(poll.offset("pc-control-9f3c-guid", 1), 0, "nothing to spread over")
end

function T.test_start_delays_the_schedule_by_the_offset()
  local driver = fake_driver()
  local device = device_with("pc-control-9f3c-guid", { pollInterval = "30" })
  poll.start(driver, device)

  local offset = poll.offset(device.device_network_id, 30)
  h.assert_true(offset > 0, "this DNI is meant to be staggered")
  local starter = timer_named(driver, "pc-poll-start")
  h.assert_equal(starter.delay, offset)
  h.assert_nil(timer_named(driver, "pc-poll"), "the schedule starts after the offset")

  -- The tiles are still primed straight away.
  h.assert_equal(timer_named(driver, "pc-poll-initial").delay, 1)

  fire(driver, "pc-poll-start")
  h.assert_equal(timer_named(driver, "pc-poll").interval, 30)
  h.assert_nil(device:get_field(fields.POLL_START_TIMER))
end

function T.test_stop_cancels_both_timers()
  local driver = fake_driver()
  local device = device_with("pc-control-9f3c-guid", { pollInterval = "30" })
  poll.start(driver, device)
  local starter = timer_named(driver, "pc-poll-start")
  fire(driver, "pc-poll-start")
  local schedule = timer_named(driver, "pc-poll")

  poll.stop(driver, device)
  h.assert_true(schedule.cancelled)
  h.assert_nil(device:get_field(fields.POLL_TIMER))
  h.assert_nil(device:get_field(fields.POLL_START_TIMER))

  -- A stop before the offset elapsed cancels the pending start too.
  poll.start(driver, device)
  local pending = timer_named(driver, "pc-poll-start")
  h.assert_true(pending ~= starter, "a restart arms a new starter")
  poll.stop(driver, device)
  h.assert_true(pending.cancelled)
end

function T.test_restarting_replaces_the_schedule()
  local driver = fake_driver()
  local device = device_with("pc-control-9f3c-guid", { pollInterval = "30" })
  poll.start(driver, device)
  fire(driver, "pc-poll-start")
  local first = timer_named(driver, "pc-poll")

  device.preferences.pollInterval = "60"
  poll.start(driver, device)
  h.assert_true(first.cancelled, "the old schedule is cancelled")
  fire(driver, "pc-poll-start")
  h.assert_equal(timer_named(driver, "pc-poll").interval, 60)
end

function T.test_identity_is_remembered_from_a_status_body()
  -- §6.5: this is how a manually added device learns its machine_id.
  local device = h.fake_device({})
  poll.remember_identity(device, { machine_id = "9f3c-guid", hostname = "DESKTOP-ABC" })
  h.assert_equal(device:get_field(fields.MACHINE_ID), "9f3c-guid")
  h.assert_equal(device:get_field(fields.HOSTNAME), "DESKTOP-ABC")

  -- A body without them leaves what is there.
  poll.remember_identity(device, {})
  h.assert_equal(device:get_field(fields.MACHINE_ID), "9f3c-guid")
end

function T.test_a_failed_poll_rewrites_the_status_summary()
  -- #78: the summary is the only pcInfo row left on screen, so the failure
  -- path has to repaint it too — otherwise it would still read "Connected".
  local caps = require "caps"
  local state = require "state"
  local device = h.fake_device({ language = "ko" })
  fields.set_state(device, state.new(state.OFF))

  rows.emit_connection(device, "unauthorized", "시크릿이 일치하지 않습니다")
  local emitted = h.emitted(device)
  h.assert_equal(h.event_value(emitted, caps.STATUS, "connection"), "unauthorized")
  h.assert_equal(h.event_value(emitted, caps.STATUS, "summary"), "연결 안 됨 · 시크릿 불일치")
  -- #85/#86: the version row goes out on a failed poll too - the driver half
  -- still answers "did my update land?" - and since #86 it is a capability of
  -- its own, while pcInfo keeps the attribute it defines.
  -- #87/#92: the service half is "v?" until a PC answers - and only until then.
  local unreached = "v? · 드라이버 " .. require("driver_version"):match("^(%d+%.%d+)")
  h.assert_equal(h.event_value(emitted, caps.VERSION, "versions"), unreached)
  h.assert_equal(h.event_value(emitted, caps.STATUS, "versions"), unreached)
end

function T.test_the_version_row_keeps_the_last_version_the_pc_reported()
  -- #92: the remembered half of the row, from the field up to the events.
  local caps = require "caps"
  local state = require "state"
  local device = h.fake_device({ language = "ko" })

  h.assert_false(fields.remember_service_version(device, {}),
    "a status body without a version changes nothing")
  h.assert_nil(fields.service_version(device))
  h.assert_false(fields.remember_service_version(device, { service_version = "" }),
    "an empty version is not a version")

  h.assert_true(fields.remember_service_version(device, { service_version = "v1.1.0" }))
  h.assert_equal(device:get_field(fields.SERVICE_VERSION), "v1.1.0",
    "the version survives in the device's field store")
  h.assert_false(fields.remember_service_version(device, { service_version = "v1.1.0" }),
    "an unchanged version is not written to the hub again")
  h.assert_true(fields.remember_service_version(device, { service_version = "v1.2.0" }),
    "a service update moves it")
  h.assert_equal(fields.service_version(device), "v1.2.0")

  local kept = state.versions("v1.2.0", "ko")
  h.assert_contains(kept, "v1.2.0")
  rows.emit_connection(device, "unreachable", "응답 없음")
  local emitted = h.emitted(device)
  h.assert_equal(h.event_value(emitted, caps.VERSION, "versions"), kept)
  h.assert_equal(h.event_value(emitted, caps.STATUS, "versions"), kept)

  -- ... and a repaint (profile change, migration) keeps it too, rather than
  -- resetting the row to "v?" on a device that has been answering for months.
  device.emitted = {}
  poll.repaint(device)
  h.assert_equal(h.event_value(h.emitted(device), caps.VERSION, "versions"), kept)
  h.assert_equal(h.event_value(h.emitted(device), caps.STATUS, "versions"), kept)
end

function T.test_last_seen_is_written_at_most_once_a_minute()
  -- #102: the row counts whole minutes, and a persisted field is a hub write.
  local device = h.fake_device({})
  local now = 1000000
  local deps = { now = function() return now end }
  h.assert_nil(fields.last_seen(device), "nothing before the first answer")

  h.assert_true(fields.remember_last_seen(device, deps.now()))
  h.assert_equal(device:get_field(fields.LAST_SEEN), 1000000)
  now = now + fields.LAST_SEEN_STEP - 1
  h.assert_false(fields.remember_last_seen(device, deps.now()), "a 10 s poll does not write every time")
  h.assert_equal(fields.last_seen(device), 1000000)
  now = 1000000 + fields.LAST_SEEN_STEP
  h.assert_true(fields.remember_last_seen(device, deps.now()))
  h.assert_equal(fields.last_seen(device), now)

  -- A hub clock that was set back is not left pointing into the future.
  now = 500
  h.assert_true(fields.remember_last_seen(device, deps.now()))
  h.assert_equal(fields.last_seen(device), 500)
end

function T.test_a_failed_poll_says_when_the_pc_was_last_seen()
  -- #102: the remembered time reaches the summary row; never seen keeps the
  -- words the row had before.
  local caps = require "caps"
  local device = h.fake_device({ language = "ko" })
  local now = 2000000
  local deps = { now = function() return now end }

  rows.emit_connection(device, "unreachable", "응답 없음", deps)
  h.assert_equal(h.event_value(h.emitted(device), caps.STATUS, "summary"), "연결 안 됨 · 응답 없음")

  fields.remember_last_seen(device, deps.now())
  now = now + 12 * 60
  device.emitted = {}
  rows.emit_connection(device, "unreachable", "응답 없음", deps)
  h.assert_equal(h.event_value(h.emitted(device), caps.STATUS, "summary"),
    "응답 없음 · 마지막 확인 12분 전")

  device.preferences.language = "en"
  device.emitted = {}
  rows.emit_connection(device, "unauthorized", "Secret does not match", deps)
  h.assert_equal(h.event_value(h.emitted(device), caps.STATUS, "summary"),
    "Not connected · Secret mismatch", "only `unreachable` says when")
end

function T.test_emit_passes_the_state_change_option_through()
  -- #86: an event whose value equals the current one is dropped by the
  -- platform, and the app - waiting for exactly that attribute - spins until it
  -- errors. A record marked `force` has to reach `emit_event` as
  -- `{ state_change = true }` (platform notes "상세 화면(detailView) 위젯").
  local caps = require "caps"
  local device = h.fake_device()
  -- Both rows have been sent once in this run already (see the next test).
  emit.rows(device, {
    { cap = caps.COMMAND, attr = "lastAction", value = "none" },
    { cap = caps.COMMAND, attr = "lastCommand", value = "없음 (None)" },
  })
  device.emitted = {}
  emit.rows(device, {
    { cap = caps.COMMAND, attr = "lastAction", value = "none", force = true },
    -- A changed value: an unchanged one would not be emitted at all.
    { cap = caps.COMMAND, attr = "lastCommand", value = "재시작 · 14:05" },
  })
  local emitted = h.emitted(device)
  h.assert_true(h.event_forced(emitted, caps.COMMAND, "lastAction"),
    "a forced record must carry state_change")
  h.assert_false(h.event_forced(emitted, caps.COMMAND, "lastCommand"),
    "an ordinary poll update must stay unforced")
end

function T.test_the_first_emit_of_a_row_in_a_run_is_forced()
  -- Dev channel, 1.1.0: after a profile move the hub held audioMute.mute =
  -- "unmuted" and dropped every unforced "unmuted" while the cloud had never
  -- stored one, so the row stayed null. The first emit per row per run is
  -- forced; the second is not; a new run (fresh device object) starts over.
  -- Event budget: the second emit of the SAME value is not made at all, so
  -- the unforced second emit here carries a new value.
  local caps = require "caps"
  local device = h.fake_device()
  emit.rows(device, { { cap = caps.COMMAND, attr = "lastCommand", value = "없음 (None)" } })
  h.assert_true(h.event_forced(h.emitted(device), caps.COMMAND, "lastCommand"), "first emit is forced")
  device.emitted = {}
  emit.rows(device, { { cap = caps.COMMAND, attr = "lastCommand", value = "없음 (None)" } })
  h.assert_equal(#device.emitted, 0, "the same value again is not emitted")
  emit.rows(device, { { cap = caps.COMMAND, attr = "lastCommand", value = "잠금 · 14:05" } })
  h.assert_false(h.event_forced(h.emitted(device), caps.COMMAND, "lastCommand"), "second emit is not")
  device.emitted = {}
  emit.rows(device, { { cap = caps.COMMAND, attr = "lastCommand", value = "없음 (None)", component = "awake" } })
  local other = h.fake_device()
  emit.rows(other, { { cap = caps.COMMAND, attr = "lastCommand", value = "없음 (None)" } })
  h.assert_true(h.event_forced(h.emitted(other), caps.COMMAND, "lastCommand"), "a new run starts over")
end

function T.test_force_rows_marks_only_the_rows_a_command_answers()
  local caps = require "caps"
  local events = {
    { cap = caps.SCHEDULE, attr = "status", value = "idle" },
    { cap = caps.SCHEDULE, attr = "summary", value = "예약 없음" },
    { cap = caps.STATUS, attr = "summary", value = "연결됨" },
  }
  emit.force_rows(events, rows.SCHEDULE_ROWS)
  h.assert_true(events[1].force, "the schedule list's own row is answered")
  h.assert_true(events[2].force)
  h.assert_nil(events[3].force, "the status summary is an ordinary update")
end

return T
