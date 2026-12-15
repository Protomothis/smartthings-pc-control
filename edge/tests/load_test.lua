-- #188: the load card (component `load`: CPU · GPU · 전력). The status's
-- `telemetry` block becomes three short texts; an ordinary poll sends one at
-- most once per wait (#194: at any change, every 15 s, longer while the
-- budget guard trips); and the card exists only on the
-- `-load` twin of each current profile, which a device moves to while its PC
-- has telemetry on (two statuses in a row, never while the PC is away).
-- #194: and the standard power meter (the app's history chart). v18's trend
-- rows are gone again (v19).

local h = require "helpers"
local caps = require "caps"
local clock = require "device.clock"
local emit = require "device.emit"
local features = require "features"
local fields = require "device.fields"
local poll = require "poll"
local profiles = require "profiles"
local rows = require "device.rows"
local state = require "state"

local T = {}

local DASH = features.LOAD_UNKNOWN
local CPU = "load/" .. caps.LOAD_CPU .. ".usage"
local GPU = "load/" .. caps.LOAD_GPU .. ".usage"
local POWER = "load/" .. caps.LOAD_POWER .. ".draw"
local METER = "load/" .. features.CAP_POWER_METER .. ".power"
local VALUE_CAPS = { [caps.LOAD_CPU] = true, [caps.LOAD_GPU] = true, [caps.LOAD_POWER] = true }

local function telemetry(t, extra)
  local b = { protocol = 1, service_version = "v1.3.0", features = {}, telemetry = t }
  for k, v in pairs(extra or {}) do
    b[k] = v
  end
  if t and t.enabled ~= false then
    b.features = { features.TELEMETRY }
  end
  return b
end

local function device_on(name, id)
  local device = h.fake_device({ ipAddress = "192.168.1.30", secret = "s" })
  device.id = id or ("load-" .. name)
  device:set_field(fields.PROFILE_NAME, name)
  device.profile = { id = name, name = name, components = h.components_for(name) }
  return device
end

local function pc_on(device)
  local s = state.new()
  s.power_state = state.ON
  fields.set_state(device, s)
  return device
end

-- The values `device` emitted on the load card's three value rows since
-- `from`, in order.
local function load_sent(device, from)
  local out = {}
  for i = (from or 0) + 1, #device.emitted do
    local e = device.emitted[i]
    if e.component == features.LOAD_COMPONENT and VALUE_CAPS[e.capability] then
      out[#out + 1] = e.value
    end
  end
  return out
end

-- Run `body(advance)` on a fake epoch clock; `advance(seconds)` moves it.
local function with_clock(body)
  local real = clock.wallclock
  local now = 1000000
  clock.wallclock = function() return now end
  local ok, err = pcall(body, function(seconds) now = now + seconds end)
  clock.wallclock = real
  if not ok then
    error(err, 0)
  end
end

--------------------------------------------------------------------------------
-- formatting
--------------------------------------------------------------------------------

function T.test_percent_is_rounded_and_capped()
  h.assert_equal(features.percent_text(37.4), "37%")
  h.assert_equal(features.percent_text(37.5), "38%")
  h.assert_equal(features.percent_text(0), "0%")
  h.assert_equal(features.percent_text(100.4), "100%")
  h.assert_equal(features.percent_text(130), "100%")
  h.assert_equal(features.percent_text(nil), DASH)
end

function T.test_power_is_the_sum_of_the_readings_there_are()
  h.assert_equal(features.watts_text(40.2, 44.9), "85 W")
  h.assert_equal(features.watts_text(nil, 30.4), "30 W")
  h.assert_equal(features.watts_text(12, nil), "12 W")
  h.assert_equal(features.watts_text(nil, nil), DASH)
end

function T.test_the_three_values_of_a_status()
  local cpu, gpu, power = features.load_values(telemetry({
    enabled = true, cpu_percent = 37.2, gpu_percent = 12, cpu_watts = 40, gpu_watts = 45,
  }))
  h.assert_deep_equal({ cpu, gpu, power }, { "37%", "12%", "85 W" })
  -- A machine without a GPU reading, nor watts: those rows have nothing.
  cpu, gpu, power = features.load_values(telemetry({ enabled = true, cpu_percent = 5 }))
  h.assert_deep_equal({ cpu, gpu, power }, { "5%", DASH, DASH })
  -- Garbage is no reading.
  cpu, gpu, power = features.load_values(telemetry({
    enabled = true, cpu_percent = "37", gpu_percent = -1, cpu_watts = 0 / 0, gpu_watts = math.huge,
  }))
  h.assert_deep_equal({ cpu, gpu, power }, { DASH, DASH, DASH })
end

function T.test_an_old_client_or_telemetry_off_has_dashes()
  for _, body in ipairs({
    { protocol = 1, service_version = "v1.2.8" },
    telemetry({ enabled = false, cpu_percent = 37 }),
    telemetry("on"),
    {},
  }) do
    local cpu, gpu, power = features.load_values(body)
    h.assert_deep_equal({ cpu, gpu, power }, { DASH, DASH, DASH })
  end
  h.assert_deep_equal({ features.load_values(nil) }, { DASH, DASH, DASH })
end

function T.test_the_records_are_cpu_gpu_power_on_the_load_component()
  local events = features.load_events(telemetry({ enabled = true, cpu_percent = 1, gpu_percent = 2, gpu_watts = 3 }))
  h.assert_equal(#events, 4)
  h.assert_deep_equal(events[1], { cap = caps.LOAD_CPU, attr = "usage", value = "1%", component = "load" })
  h.assert_deep_equal(events[2], { cap = caps.LOAD_GPU, attr = "usage", value = "2%", component = "load" })
  h.assert_deep_equal(events[3], { cap = caps.LOAD_POWER, attr = "draw", value = "3 W", component = "load" })
  -- #194: the power meter, last.
  h.assert_deep_equal(events[4], { cap = "powerMeter", attr = "power", value = { value = 3, unit = "W" },
    component = "load" })
  -- No block at all (a client older than v1.3.0): no records.
  h.assert_deep_equal(features.load_events({ protocol = 1 }), {})
  -- The status rows carry them.
  local all = state.apply_status(nil, telemetry({ enabled = true, cpu_percent = 50 }), {})
  h.assert_equal(h.component_value(all, "load", caps.LOAD_CPU, "usage"), "50%")
  -- The never-polled defaults: dashes.
  local initial = state.initial_rows("ko", nil, nil, nil)
  h.assert_equal(h.component_value(initial, "load", caps.LOAD_POWER, "draw"), DASH)
end

function T.test_telemetry_on_reads_enabled_then_features()
  h.assert_true(features.telemetry_on(telemetry({ enabled = true })))
  h.assert_false(features.telemetry_on(telemetry({ enabled = false })))
  -- `enabled` wins over the feature list.
  h.assert_false(features.telemetry_on({ features = { "telemetry" }, telemetry = { enabled = false } }))
  -- Without `enabled`: the feature list.
  h.assert_true(features.telemetry_on({ features = { "telemetry" }, telemetry = { cpu_percent = 3 } }))
  h.assert_false(features.telemetry_on({ features = {}, telemetry = { cpu_percent = 3 } }))
  -- An old client, and nothing at all.
  h.assert_false(features.telemetry_on({ protocol = 1, features = { "audio" } }))
  h.assert_false(features.telemetry_on(nil))
end

--------------------------------------------------------------------------------
-- the step rule
--------------------------------------------------------------------------------

function T.test_a_value_moves_at_any_change_after_the_wait()
  -- #194: no step any more - one point or one watt is enough.
  h.assert_false(features.load_moved("37%", "37%"))
  h.assert_true(features.load_moved("37%", "38%"))
  h.assert_true(features.load_moved("37%", "36%"))
  h.assert_true(features.load_moved("85 W", "86 W"))
  -- A step waits for LOAD_MIN_SECONDS (15 s) since the row last went out,
  -- less a fifth for the poll timer's drift; a backed-off wait the same way.
  h.assert_false(features.load_moved("37%", "80%", 11))
  h.assert_true(features.load_moved("37%", "80%", 12))
  h.assert_true(features.load_moved("37%", "80%", 15))
  h.assert_false(features.load_moved("37%", "80%", 47, 60))
  h.assert_true(features.load_moved("37%", "80%", 48, 60))
  h.assert_true(features.load_moved("37%", "80%", -5), "a clock set back")
  h.assert_true(features.load_moved("37%", DASH, 1), "to — at once")
  h.assert_true(features.load_moved(DASH, "37%", 1), "from — at once")
  -- To and from "—" always.
  h.assert_true(features.load_moved("37%", DASH))
  h.assert_true(features.load_moved(DASH, "1%"))
  h.assert_true(features.load_moved(nil, "1%"))
end

function T.test_an_ordinary_poll_sends_a_load_row_once_it_changed()
  with_clock(function(advance)
  local device = device_on(profiles.PC_LOAD, "step")
  -- One wait apart, so only the step decides here.
  local function poll_with(cpu, watts)
    advance(features.LOAD_MIN_SECONDS)
    local before = #device.emitted
    emit.rows(device, features.load_records({ cpu, DASH, watts }))
    return load_sent(device, before)
  end
  -- The first emit of a run goes, forced.
  h.assert_deep_equal(poll_with("37%", "85 W"), { "37%", DASH, "85 W" })
  h.assert_true(h.component_forced(h.emitted(device), "load", caps.LOAD_CPU, "usage"))
  -- #194: the same text sends nothing; a point or a watt is a change.
  h.assert_deep_equal(poll_with("37%", "85 W"), {})
  h.assert_deep_equal(poll_with("38%", "85 W"), { "38%" })
  h.assert_nil(device.emitted[#device.emitted].options)
  h.assert_deep_equal(poll_with("42%", "88 W"), { "42%", "88 W" })
  h.assert_deep_equal(poll_with("42%", "93 W"), { "93 W" })
  -- To "—" and back, whatever the size.
  h.assert_deep_equal(poll_with(DASH, "93 W"), { DASH })
  h.assert_deep_equal(poll_with("43%", "93 W"), { "43%" })
  h.assert_equal(emit.sent_value(device, CPU), "43%")
  h.assert_equal(emit.sent_value(device, POWER), "93 W")
  h.assert_equal(emit.sent_value(device, GPU), DASH)
  -- A forced emit (an answer, a rotation) carries the latest value anyway.
  local before = #device.emitted
  emit.rows(device, features.load_records({ "44%", DASH, "93 W" }), { reason = "answer" })
  h.assert_deep_equal(load_sent(device, before), { "44%", DASH, "93 W" })
  end)
end

function T.test_a_busy_pc_at_ten_seconds_sends_a_load_row_once_per_wait_at_most()
  with_clock(function(advance)
    local device = device_on(profiles.PC_LOAD, "busy")
    -- Every poll swings by 30 points and 40 W: each a step.
    local count = { cpu = 0, gpu = 0, power = 0 }
    local times = { cpu = {}, power = {} }
    local t = 0
    for i = 0, 17 do
      local high = i % 2 == 0
      local before = #device.emitted
      emit.rows(device, features.load_records({ high and "80%" or "50%", high and "70%" or "40%",
        high and "200 W" or "160 W" }))
      for j = before + 1, #device.emitted do
        local e = device.emitted[j]
        if e.capability == caps.LOAD_CPU then
          count.cpu = count.cpu + 1
          times.cpu[#times.cpu + 1] = t
        elseif e.capability == caps.LOAD_GPU then
          count.gpu = count.gpu + 1
        elseif e.capability == caps.LOAD_POWER then
          count.power = count.power + 1
          times.power[#times.power + 1] = t
        end
      end
      advance(10)
      t = t + 10
    end
    -- 180 s: the first send at 0, then the first poll 15 s on whose value
    -- differs from the one shown (at 20 it is the same "80%" again) - six per
    -- row, not 18, never two inside 15 s.
    h.assert_deep_equal(times.cpu, { 0, 30, 60, 90, 120, 150 })
    h.assert_deep_equal(times.power, { 0, 30, 60, 90, 120, 150 })
    h.assert_equal(count.gpu, 6)
    -- A move to "—" goes at once, and back from it too.
    advance(10)
    local before = #device.emitted
    emit.rows(device, features.load_records({ DASH, "40%", "160 W" }))
    h.assert_deep_equal(load_sent(device, before), { DASH })
    advance(1)
    before = #device.emitted
    emit.rows(device, features.load_records({ "20%", "40%", "160 W" }))
    h.assert_deep_equal(load_sent(device, before), { "20%" })
    -- And a forced emit does not wait either.
    advance(1)
    before = #device.emitted
    emit.rows(device, features.load_records({ "90%", "10%", "50 W" }), { reason = "rotate" })
    h.assert_deep_equal(load_sent(device, before), { "90%", "10%", "50 W" })
  end)
end

function T.test_a_profile_without_the_card_sends_nothing()
  local device = device_on(profiles.PC, "no-card")
  emit.rows(device, features.load_records({ "37%", "12%", "85 W" }))
  h.assert_deep_equal(load_sent(device), {})
end

function T.test_a_pc_that_is_away_shows_dashes_on_the_card()
  local device = device_on(profiles.PC_LOAD, "away")
  emit.rows(device, features.load_records({ "37%", "12%", "85 W" }))
  local s = state.new()
  s.power_state = state.OFF
  local offline = rows.offline_rows(device, s)
  h.assert_equal(h.component_value(offline, "load", caps.LOAD_CPU, "usage"), DASH)
  h.assert_equal(h.component_value(offline, "load", caps.LOAD_GPU, "usage"), DASH)
  h.assert_equal(h.component_value(offline, "load", caps.LOAD_POWER, "draw"), DASH)
  local before = #device.emitted
  rows.emit_offline(device, s)
  h.assert_deep_equal(load_sent(device, before), { DASH, DASH, DASH })
  -- A PC that stays off costs nothing more.
  before = #device.emitted
  rows.emit_offline(device, s)
  h.assert_deep_equal(load_sent(device, before), {})
end

--------------------------------------------------------------------------------
-- the profiles
--------------------------------------------------------------------------------

function T.test_the_six_current_names_and_one_function_for_them()
  h.assert_equal(profiles.target(false, false, false), "pc.v19")
  h.assert_equal(profiles.target(false, true, false), "pc-battery.v19")
  h.assert_equal(profiles.target(true, false, false), "pc-server.v19")
  h.assert_equal(profiles.target(false, false, true), "pc-load.v19")
  h.assert_equal(profiles.target(false, true, true), "pc-battery-load.v19")
  h.assert_equal(profiles.target(true, false, true), "pc-server-load.v19")
  h.assert_equal(profiles.target(true, true, true), "pc-server-load.v19", "a server has no battery twin")
  for _, name in ipairs({ "pc-load.v19", "pc-battery-load.v19", "pc-server-load.v19" }) do
    h.assert_true(profiles.is_current(name), name)
    h.assert_true(profiles.load_of(name), name)
    h.assert_true(profiles.is_shipped(name), name)
  end
  h.assert_false(profiles.load_of("pc-battery.v19"))
  h.assert_nil(profiles.load_of("pc.v13"), "not current")
  h.assert_true(profiles.battery_of("pc-battery-load.v19"))
  h.assert_false(profiles.battery_of("pc-load.v19"))
  h.assert_nil(profiles.battery_of("pc-server-load.v19"))
  h.assert_true(profiles.is_server("pc-server-load.v19"))
  h.assert_equal(profiles.for_battery(true, true), "pc-battery-load.v19")
  h.assert_equal(profiles.for_platform("linux", false, false, true), "pc-server-load.v19")
end

function T.test_two_statuses_with_telemetry_add_the_card_and_two_without_take_it()
  for _, case in ipairs({
    { "pc.v19", "pc-load.v19" },
    { "pc-battery.v19", "pc-battery-load.v19" },
    { "pc-server.v19", "pc-server-load.v19" },
  }) do
    profiles.reset()
    local device = device_on(case[1])
    h.assert_nil(profiles.apply_load(device, true), case[1] .. ": one status is not enough")
    h.assert_equal(profiles.apply_load(device, true), case[2], case[1])
    h.assert_deep_equal(device.metadata_updates, { { profile = case[2] } }, case[1])
    h.assert_true(profiles.has_load(device), case[1] .. ": remembered")
    h.assert_nil(profiles.apply_load(device, true), "settled")
    h.assert_nil(profiles.apply_load(device, false))
    h.assert_equal(profiles.apply_load(device, false), case[1], case[2] .. " back")
    h.assert_false(profiles.has_load(device))
    h.assert_equal(#device.metadata_updates, 2)
  end
end

function T.test_a_flapping_telemetry_moves_nothing()
  profiles.reset()
  local device = device_on("pc.v19", "flapping-load")
  for _, on in ipairs({ true, false, true, false, true }) do
    h.assert_nil(profiles.apply_load(device, on))
  end
  h.assert_equal(#device.metadata_updates, 0)
end

function T.test_battery_and_platform_moves_keep_the_card()
  profiles.reset()
  local device = device_on("pc-load.v19", "compose")
  profiles.apply_battery(device, true)
  h.assert_equal(profiles.apply_battery(device, true), "pc-battery-load.v19")
  profiles.apply_platform(device, "linux", false)
  h.assert_equal(profiles.apply_platform(device, "linux", false), "pc-server-load.v19")
  -- The way back lands on the battery half HAS_BATTERY says, card kept.
  profiles.apply_platform(device, "windows", false)
  h.assert_equal(profiles.apply_platform(device, "windows", false), "pc-battery-load.v19")
  -- And telemetry going off keeps the battery.
  profiles.apply_load(device, false)
  h.assert_equal(profiles.apply_load(device, false), "pc-battery.v19")
end

function T.test_a_poll_follows_telemetry_but_never_while_the_pc_is_away()
  profiles.reset()
  local device = device_on("pc.v19", "polled-load")
  local fake = { timers = {} }
  function fake:call_with_delay(delay, fn, name)
    self.timers[#self.timers + 1] = { delay = delay, fn = fn, name = name }
  end
  local on = telemetry({ enabled = true, cpu_percent = 10 })
  -- Off, asleep, app down: no vote, no move.
  for _, s in ipairs({
    { power_state = state.OFF }, { power_state = state.SLEEPING },
    { power_state = state.UNKNOWN }, { power_state = state.ON, app_down = true },
  }) do
    local st = state.new()
    for k, v in pairs(s) do
      st[k] = v
    end
    fields.set_state(device, st)
    for _ = 1, 3 do
      h.assert_nil(poll.follow_battery(fake, device, on))
    end
  end
  h.assert_equal(#device.metadata_updates, 0)
  -- On: two statuses.
  pc_on(device)
  h.assert_nil(poll.follow_battery(fake, device, on))
  h.assert_equal(poll.follow_battery(fake, device, on), "pc-load.v19")
  h.assert_equal(fake.timers[#fake.timers].name, "load-profile")
  -- No body says nothing: a push without one moves nothing.
  for _ = 1, 3 do
    h.assert_nil(poll.follow_battery(fake, device, nil))
  end
  -- An old client (no telemetry key) takes the card away again.
  local old = { protocol = 1, service_version = "v1.2.8" }
  h.assert_nil(poll.follow_battery(fake, device, old))
  h.assert_equal(poll.follow_battery(fake, device, old), "pc.v19")
  h.assert_deep_equal(device.metadata_updates, { { profile = "pc-load.v19" }, { profile = "pc.v19" } })
end

function T.test_a_v13_device_migrates_to_v19_and_keeps_its_halves()
  h.assert_false(profiles.is_current("pc.v13"))
  h.assert_true(profiles.is_shipped("pc.v13"), "v13 stays packaged")
  h.assert_equal(profiles.migration_for("pc.v13"), "pc.v19")
  h.assert_equal(profiles.migration_for("pc-battery.v13"), "pc-battery.v19")
  h.assert_equal(profiles.migration_for("pc.v13", true), "pc-battery.v19")
  -- A device whose statuses already settled on telemetry lands on the card.
  h.assert_equal(profiles.migration_for("pc.v13", false, true), "pc-load.v19")
  h.assert_equal(profiles.migration_for("pc-battery.v13", false, true), "pc-battery-load.v19")
  -- `ensure` moves it on the first init.
  for _, case in ipairs({ { "pc.v13", "pc.v19" }, { "pc-battery.v13", "pc-battery.v19" } }) do
    profiles.reset()
    local device = device_on(case[1], "v13-" .. case[1])
    h.assert_equal(profiles.ensure(device), case[2], case[1])
    h.assert_deep_equal(device.metadata_updates, { { profile = case[2] } }, case[1])
  end
end

function T.test_the_card_is_on_the_load_profiles_only()
  for _, name in ipairs({ "pc.v19", "pc-battery.v19", "pc-server.v19" }) do
    h.assert_nil(h.components_for(name).load, name)
  end
  -- The files: the three values first (the main screen previews the first
  -- three state rows), then #194's power meter.
  local dir = h.SRC_DIR .. "/../profiles/"
  for _, file in ipairs({ "pc-load-v19.yml", "pc-battery-load-v19.yml", "pc-server-load-v19.yml" }) do
    local text = h.read_file(dir .. file):gsub("\r\n", "\n")
    h.assert_contains(text, "\n  - id: load\n    label: 사용률\n    capabilities:\n"
      .. "      - id: " .. caps.LOAD_CPU .. "\n        version: 1\n"
      .. "      - id: " .. caps.LOAD_GPU .. "\n        version: 1\n"
      .. "      - id: " .. caps.LOAD_POWER .. "\n        version: 1\n"
      .. "      - id: powerMeter\n        version: 1\n", file)
  end
  for _, file in ipairs({ "pc-v19.yml", "pc-battery-v19.yml", "pc-server-v19.yml", "pc-v13.yml" }) do
    h.assert_nil(h.read_file(dir .. file):find("id: load", 1, true), file)
  end
end

function T.test_a_hub_without_the_new_definitions_still_loads_the_rest()
  local real = require "st.capabilities"
  local hub = setmetatable({}, {
    __index = function(_, id)
      if id == caps.LOAD_CPU or id == caps.LOAD_GPU or id == caps.LOAD_POWER then
        error("unknown capability " .. id)
      end
      return real[id]
    end,
  })
  local loaded, missing = caps.load(hub)
  h.assert_deep_equal(missing, { caps.LOAD_CPU, caps.LOAD_GPU, caps.LOAD_POWER })
  h.assert_true(loaded.command ~= nil and loaded.toast ~= nil)
  h.assert_nil(loaded.load_cpu)
end


--------------------------------------------------------------------------------
-- #194: the power meter, the wait and the back-off
--------------------------------------------------------------------------------

function T.test_the_readings_of_a_status()
  h.assert_nil(features.load_readings({ protocol = 1 }), "an old client")
  h.assert_deep_equal(features.load_readings(telemetry({ enabled = false, cpu_percent = 3 })), {})
  h.assert_deep_equal(features.load_readings(telemetry({
    enabled = true, cpu_percent = 37, cpu_watts = 40.5, gpu_watts = 44,
  })), { cpu = 37, cpu_watts = 40.5, gpu_watts = 44, watts = 84.5 })
  -- No watts at all: no sum, and the power meter says 0 (never "-").
  local r = features.load_readings(telemetry({ enabled = true, cpu_percent = 5 }))
  h.assert_nil(r.watts)
  h.assert_deep_equal(features.power_meter_value(r.watts), { value = 0, unit = "W" })
  h.assert_deep_equal(features.power_meter_value(84.5), { value = 85, unit = "W" })
end

function T.test_the_meter_goes_after_the_same_wait()
  local function w(value) return { value = value, unit = "W" } end
  h.assert_false(features.meter_moved(w(85), w(85), 600))
  h.assert_false(features.meter_moved(w(85), w(86), 11))
  h.assert_true(features.meter_moved(w(85), w(86), 12))
  h.assert_false(features.meter_moved(w(85), w(86), 47, 60), "backed off")
  h.assert_true(features.meter_moved(w(85), w(86), 48, 60))
  -- To and from 0 (the PC away) at once, like the text row's "—".
  h.assert_true(features.meter_moved(w(85), w(0), 1))
  h.assert_true(features.meter_moved(w(0), w(85), 1))
end

-- Poll `device` every `step` seconds for `seconds` with `status_at(i)` as the
-- PC's answer; returns the load card's events with their time.
local function run_polls(device, step, seconds, status_at)
  local Driver = require "st.driver"
  local client = require "client"
  local log = require "log"
  local real = client.get_status
  local out = {}
  with_clock(function(advance)
    local d = Driver("load", {})
    local i = 0
    client.get_status = function()
      local body = status_at(i)
      if body == nil then
        return false, nil, "unreachable"
      end
      return true, body, nil
    end
    log.reset()
    local ok, err = pcall(function()
      for t = 0, seconds - 1, step do
        i = i + 1
        local before = #device.emitted
        poll.once(d, device)
        for j = before + 1, #device.emitted do
          local e = device.emitted[j]
          if e.component == features.LOAD_COMPONENT then
            out[#out + 1] = { at = t, key = emit.row_key({ cap = e.capability, attr = e.attribute,
              component = e.component }), value = e.value }
          end
        end
        if i == 1 then
          -- The run's first poll sends every row once, forced - the known
          -- burst (budget_test); what follows is what this card adds. That
          -- burst trips the guard on a device with no state cache; its
          -- back-off has its own test.
          log.reset()
          device:set_field(fields.LOAD_BACKOFF, nil)
        end
        advance(step)
      end
    end)
    client.get_status = real
    if not ok then
      error(err, 0)
    end
  end)
  return out
end

local function budget_warned()
  for _, entry in ipairs(require("log").entries) do
    if entry.level == "warn" and tostring(entry[1]):find("event budget", 1, true) ~= nil then
      return true
    end
  end
  return false
end

function T.test_a_busy_pc_on_the_default_poll_moves_its_card_every_poll_within_the_budget()
  profiles.reset()
  local device = pc_on(device_on(profiles.PC_LOAD, "card-busy"))
  device:set_field(fields.ROWS_PAINTED, poll.ROWS_VERSION)
  -- CPU 20 % / 60 %, watts 120 / 160 on alternate polls, GPU 50 %: the CPU,
  -- power and meter rows change every poll.
  local step = poll.DEFAULT_INTERVAL
  local events = run_polls(device, step, 420, function(i)
    local high = i % 2 == 0
    return telemetry({ enabled = true, cpu_percent = high and 60 or 20, gpu_percent = 50,
      cpu_watts = high and 60 or 20, gpu_watts = 100 })
  end)
  local last, changes = {}, {}
  for _, e in ipairs(events) do
    local prev = last[e.key]
    if prev and h.render(prev.value) ~= h.render(e.value) then
      h.assert_true(e.at - prev.at >= features.LOAD_MIN_SECONDS,
        e.key .. " at " .. e.at .. " after " .. prev.at)
      changes[#changes + 1] = e
    end
    last[e.key] = { at = e.at, value = e.value }
  end
  -- Every poll now: the CPU row follows each swing (the old minute showed
  -- one value in four).
  local cpu = 0
  for _, e in ipairs(changes) do
    if e.key == CPU then
      cpu = cpu + 1
    end
  end
  h.assert_equal(cpu, 420 // step - 1)
  -- Four rows, one change each per 15 s: at most 16 a minute, 4 in any 10 s.
  for from = 0, 360, step do
    local minute, ten = 0, 0
    for _, e in ipairs(changes) do
      if e.at >= from and e.at < from + 60 then
        minute = minute + 1
      end
      if e.at >= from and e.at < from + 10 then
        ten = ten + 1
      end
    end
    h.assert_true(minute <= 16, "minute from " .. from .. ": " .. minute)
    h.assert_true(ten <= 4, "10 s from " .. from .. ": " .. ten)
  end
  h.assert_true(type(emit.sent_value(device, METER)) == "table")
  h.assert_false(budget_warned(), "event budget warning")
end

function T.test_a_ten_second_poll_moves_the_card_every_other_poll()
  profiles.reset()
  local device = pc_on(device_on(profiles.PC_LOAD, "card-ten"))
  device.preferences.pollInterval = 10
  device:set_field(fields.ROWS_PAINTED, poll.ROWS_VERSION)
  -- A new CPU value every poll: the row waits its 15 s, so every 20 s.
  local events = run_polls(device, 10, 120, function(i)
    return telemetry({ enabled = true, cpu_percent = i, gpu_percent = 50 })
  end)
  local times = {}
  for _, e in ipairs(events) do
    if e.key == CPU then
      times[#times + 1] = e.at
    end
  end
  h.assert_deep_equal(times, { 0, 20, 40, 60, 80, 100 })
end

function T.test_an_idle_pc_sends_no_card_rows()
  profiles.reset()
  local device = pc_on(device_on(profiles.PC_LOAD, "card-idle"))
  device:set_field(fields.ROWS_PAINTED, poll.ROWS_VERSION)
  local events = run_polls(device, poll.DEFAULT_INTERVAL, 300, function()
    return telemetry({ enabled = true, cpu_percent = 3, gpu_percent = 1, cpu_watts = 5 })
  end)
  -- The first poll's forced rows, then only the rotation's repeats (never
  -- the meter, `emit.DURATION_ROWS`): no value moved.
  for _, e in ipairs(events) do
    if e.at > 0 then
      h.assert_true(e.key ~= METER, "the meter at " .. e.at)
    end
  end
  local changed = {}
  for _, e in ipairs(events) do
    if changed[e.key] ~= nil then
      h.assert_equal(h.render(e.value), changed[e.key], e.key)
    end
    changed[e.key] = h.render(e.value)
  end
end

function T.test_the_budget_guard_backs_the_card_off_and_it_recovers()
  with_clock(function(advance)
    local log = require "log"
    log.reset()
    local device = device_on(profiles.PC_LOAD, "backoff")
    h.assert_equal(emit.load_min_seconds(device), 15)
    -- A burst over the guard: 15 -> 30 s.
    local function burst()
      for i = 1, emit.BUDGET_EVENTS + 1 do
        emit.rows(device, { { cap = caps.TOAST, attr = "lastMessage", value = "m" .. i } })
      end
    end
    burst()
    h.assert_true(budget_warned())
    h.assert_equal(emit.load_min_seconds(device), 30)
    -- A burst in the next window: 60 s, and no further.
    advance(emit.BUDGET_SECONDS)
    burst()
    h.assert_equal(emit.load_min_seconds(device), 60)
    advance(emit.BUDGET_SECONDS)
    burst()
    h.assert_equal(emit.load_min_seconds(device), 60, "at most LOAD_BACKOFF_MAX doublings")
    -- While backed off, a card row waits the longer time.
    emit.rows(device, features.load_records({ "10%", "1%", "5 W" }))
    advance(30)
    local before = #device.emitted
    emit.rows(device, features.load_records({ "50%", "1%", "5 W" }))
    h.assert_deep_equal(load_sent(device, before), {}, "30 s is not enough at 60")
    advance(30)
    emit.rows(device, features.load_records({ "50%", "1%", "5 W" }))
    h.assert_deep_equal(load_sent(device, before), { "50%" })
    -- To "—" still at once.
    advance(1)
    before = #device.emitted
    emit.rows(device, features.load_records({ DASH, "1%", "5 W" }))
    h.assert_deep_equal(load_sent(device, before), { DASH })
    -- Quiet periods halve it again: 60 -> 30 -> 15.
    advance(emit.LOAD_BACKOFF_SECONDS)
    h.assert_equal(emit.load_min_seconds(device), 30)
    advance(emit.LOAD_BACKOFF_SECONDS)
    h.assert_equal(emit.load_min_seconds(device), 15)
    h.assert_nil(device:get_field(fields.LOAD_BACKOFF))
  end)
end

function T.test_the_meter_is_not_in_the_rotation()
  -- #174/#194: a routine may wait on "power below 5 W for 10 minutes"; a
  -- forced repeat of the same value would restart it.
  local device = device_on(profiles.PC_LOAD, "meter-rotation")
  local before
  with_clock(function(advance)
    emit.rows(device, features.load_records({ "1%", "2%", "3 W" }, 3))
    before = #device.emitted
    for _ = 1, 40 do
      advance(30)
      emit.rotate(device, 30)
    end
  end)
  local meter, others = 0, 0
  for i = before + 1, #device.emitted do
    if device.emitted[i].capability == features.CAP_POWER_METER then
      meter = meter + 1
    else
      others = others + 1
    end
  end
  h.assert_equal(meter, 0)
  h.assert_true(others > 0, "the rotation ran")
end

function T.test_a_pc_that_goes_away_zeroes_the_meter()
  profiles.reset()
  local device = pc_on(device_on(profiles.PC_LOAD, "card-away"))
  device:set_field(fields.ROWS_PAINTED, poll.ROWS_VERSION)
  -- Three minutes on at 30 %, then unreachable for three (two failures make
  -- it off).
  local events = run_polls(device, 30, 360, function(i)
    if i <= 6 then
      return telemetry({ enabled = true, cpu_percent = 30, gpu_watts = 90 })
    end
    return nil
  end)
  local meter_zero_at
  for _, e in ipairs(events) do
    if e.key == METER and e.value.value == 0 and not meter_zero_at then
      meter_zero_at = e.at
    end
  end
  h.assert_true(meter_zero_at ~= nil, "the meter goes to 0 when the PC is off")
  h.assert_equal(emit.sent_value(device, CPU), DASH)
end

return T
