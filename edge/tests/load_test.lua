-- #188: the load card (component `load`: CPU · GPU · 전력; #199, v21: CPU ·
-- 메모리 · GPU · 전력). The status's `telemetry` block becomes three short
-- texts and a meter; an ordinary poll sends one at
-- most once per wait (#194: at any change, every 15 s, longer while the
-- budget guard trips); and the card exists only on the
-- `-load` twin of each current profile, which a device moves to while its PC
-- has telemetry on (two statuses in a row, never while the PC is away).
-- #194: the standard power meter (the app's history chart) is the power row.
-- v18's trend rows are gone again (v19), v19's power text row too (v20).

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
local METER = "load/" .. features.CAP_POWER_METER .. ".power"
local MEM = "load/" .. caps.LOAD_MEM .. ".usage"
-- The rows `load_sent` watches: CPU and GPU. #199's memory row is its own
-- (`mem_sent`), so the older tests keep their sequences.
local VALUE_CAPS = { [caps.LOAD_CPU] = true, [caps.LOAD_GPU] = true }

-- The card's records for CPU, GPU and the meter; #199: the memory row (in
-- between, `LOAD_ROWS`) a steady value unless given.
local function card(cpu, gpu, watts, mem)
  return features.load_records({ cpu, mem or "50%", gpu }, watts)
end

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

-- The values `device` emitted on the load card's two text rows since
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

-- #199: the same for the memory row.
local function mem_sent(device, from)
  local out = {}
  for i = (from or 0) + 1, #device.emitted do
    local e = device.emitted[i]
    if e.component == features.LOAD_COMPONENT and e.capability == caps.LOAD_MEM then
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

function T.test_the_values_of_a_status()
  local status = telemetry({ enabled = true, cpu_percent = 37.2, mem_percent = 52.4, gpu_percent = 12,
    cpu_watts = 40, gpu_watts = 45 })
  h.assert_deep_equal({ features.load_values(status) }, { "37%", "52%", "12%" })
  h.assert_equal(features.load_readings(status).watts, 85, "the meter's sum")
  -- A machine without a GPU reading: that row has nothing.
  h.assert_deep_equal({ features.load_values(telemetry({ enabled = true, cpu_percent = 5 })) }, { "5%", DASH, DASH })
  -- Garbage is no reading.
  status = telemetry({ enabled = true, cpu_percent = "37", mem_percent = 0 / 0, gpu_percent = -1, cpu_watts = 0 / 0,
    gpu_watts = math.huge })
  h.assert_deep_equal({ features.load_values(status) }, { DASH, DASH, DASH })
  h.assert_nil(features.load_readings(status).watts)
end

function T.test_an_old_client_or_telemetry_off_has_dashes()
  for _, body in ipairs({
    { protocol = 1, service_version = "v1.2.8" },
    telemetry({ enabled = false, cpu_percent = 37 }),
    telemetry("on"),
    {},
  }) do
    h.assert_deep_equal({ features.load_values(body) }, { DASH, DASH, DASH })
  end
  h.assert_deep_equal({ features.load_values(nil) }, { DASH, DASH, DASH })
end

function T.test_the_records_are_cpu_mem_gpu_power_on_the_load_component()
  local events = features.load_events(telemetry({ enabled = true, cpu_percent = 1, mem_percent = 4, gpu_percent = 2,
    gpu_watts = 3 }))
  h.assert_equal(#events, 4)
  h.assert_deep_equal(events[1], { cap = caps.LOAD_CPU, attr = "usage", value = "1%", component = "load" })
  -- #199: memory second, so the preview reads CPU · 메모리 · GPU.
  h.assert_deep_equal(events[2], { cap = caps.LOAD_MEM, attr = "usage", value = "4%", component = "load" })
  h.assert_deep_equal(events[3], { cap = caps.LOAD_GPU, attr = "usage", value = "2%", component = "load" })
  -- #194: the power meter, last - the card's only power row (v20).
  h.assert_deep_equal(events[4], { cap = "powerMeter", attr = "power", value = { value = 3, unit = "W" },
    component = "load" })
  -- No block at all (a client older than v1.3.0): no records.
  h.assert_deep_equal(features.load_events({ protocol = 1 }), {})
  -- The status rows carry them.
  local all = state.apply_status(nil, telemetry({ enabled = true, cpu_percent = 50 }), {})
  h.assert_equal(h.component_value(all, "load", caps.LOAD_CPU, "usage"), "50%")
  -- The never-polled defaults: dashes.
  local initial = state.initial_rows("ko", nil, nil, nil)
  h.assert_equal(h.component_value(initial, "load", caps.LOAD_GPU, "usage"), DASH)
  h.assert_equal(h.component_value(initial, "load", caps.LOAD_MEM, "usage"), DASH)
end

--------------------------------------------------------------------------------
-- #199: the memory row
--------------------------------------------------------------------------------

function T.test_the_memory_row_is_a_percent_like_the_cpu_row()
  local function mem(t)
    return select(2, features.load_values(telemetry(t)))
  end
  h.assert_equal(mem({ enabled = true, mem_percent = 52.4 }), "52%")
  h.assert_equal(mem({ enabled = true, mem_percent = 52.5 }), "53%")
  h.assert_equal(mem({ enabled = true, mem_percent = 0 }), "0%")
  h.assert_equal(mem({ enabled = true, mem_percent = 100 }), "100%")
  h.assert_equal(mem({ enabled = true, mem_percent = 100.4 }), "100%")
  -- null, a string, a negative: no reading.
  h.assert_equal(mem({ enabled = true, cpu_percent = 3 }), DASH)
  h.assert_equal(mem({ enabled = true, mem_percent = "52" }), DASH)
  h.assert_equal(mem({ enabled = true, mem_percent = -1 }), DASH)
  h.assert_equal(features.load_readings(telemetry({ enabled = true, mem_percent = 52.4 })).mem, 52.4)
  -- Off: a dash like the others.
  h.assert_equal(mem({ enabled = false, mem_percent = 52 }), DASH)
end

function T.test_a_client_without_mem_percent_shows_a_dash_on_the_memory_row()
  -- A v1.3.0 client: telemetry on, no `mem_percent` key - the other rows
  -- read, the memory row is "—" (never "" or a missing record).
  local events = features.load_events(telemetry({ enabled = true, cpu_percent = 37, gpu_percent = 12,
    cpu_watts = 40, gpu_readable = true, watts_readable = true }))
  h.assert_equal(h.component_value(events, "load", caps.LOAD_CPU, "usage"), "37%")
  h.assert_equal(h.component_value(events, "load", caps.LOAD_MEM, "usage"), DASH)
  h.assert_equal(h.component_value(events, "load", caps.LOAD_GPU, "usage"), "12%")
  -- And through a poll's rows to the hub.
  local device = device_on(profiles.PC_LOAD, "mem-old-client")
  emit.rows(device, events)
  h.assert_equal(emit.sent_value(device, MEM), DASH)
  h.assert_equal(emit.sent_value(device, CPU), "37%")
end

function T.test_the_memory_row_waits_like_the_cpu_row()
  with_clock(function(advance)
    local device = device_on(profiles.PC_LOAD, "mem-step")
    local function poll_with(mem, wait)
      advance(wait or features.LOAD_MIN_SECONDS)
      local before = #device.emitted
      emit.rows(device, card("37%", "5%", nil, mem))
      return mem_sent(device, before)
    end
    -- The first emit of a run goes, forced.
    h.assert_deep_equal(poll_with("52%"), { "52%" })
    h.assert_true(h.component_forced(h.emitted(device), "load", caps.LOAD_MEM, "usage"))
    -- The same text sends nothing; a point is a change once the wait is over.
    h.assert_deep_equal(poll_with("52%"), {})
    h.assert_deep_equal(poll_with("53%"), { "53%" })
    h.assert_deep_equal(poll_with("60%", 5), {}, "inside the wait")
    h.assert_deep_equal(poll_with("60%", 10), { "60%" })
    -- To and from "—" at once.
    h.assert_deep_equal(poll_with(DASH, 1), { DASH })
    h.assert_deep_equal(poll_with("61%", 1), { "61%" })
    -- A forced emit carries the latest value anyway.
    advance(1)
    local before = #device.emitted
    emit.rows(device, card("37%", "5%", nil, "70%"), { reason = "answer" })
    h.assert_deep_equal(mem_sent(device, before), { "70%" })
    h.assert_equal(emit.sent_value(device, MEM), "70%")
  end)
end

function T.test_a_pc_that_is_away_shows_a_dash_on_the_memory_row()
  local device = device_on(profiles.PC_LOAD, "mem-away")
  emit.rows(device, card("37%", "12%", 85, "52%"))
  local s = state.new()
  s.power_state = state.SLEEPING
  h.assert_equal(h.component_value(rows.offline_rows(device, s), "load", caps.LOAD_MEM, "usage"), DASH)
  rows.emit_offline(device, s)
  h.assert_equal(emit.sent_value(device, MEM), DASH)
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
  local function poll_with(cpu, gpu)
    advance(features.LOAD_MIN_SECONDS)
    local before = #device.emitted
    emit.rows(device, card(cpu, gpu))
    return load_sent(device, before)
  end
  -- The first emit of a run goes, forced.
  h.assert_deep_equal(poll_with("37%", DASH), { "37%", DASH })
  h.assert_true(h.component_forced(h.emitted(device), "load", caps.LOAD_CPU, "usage"))
  -- #194: the same text sends nothing; a point is a change.
  h.assert_deep_equal(poll_with("37%", DASH), {})
  h.assert_deep_equal(poll_with("38%", DASH), { "38%" })
  h.assert_nil(device.emitted[#device.emitted].options)
  h.assert_deep_equal(poll_with("42%", "5%"), { "42%", "5%" })
  h.assert_deep_equal(poll_with("42%", "6%"), { "6%" })
  -- To "—" and back, whatever the size.
  h.assert_deep_equal(poll_with(DASH, "6%"), { DASH })
  h.assert_deep_equal(poll_with("43%", "6%"), { "43%" })
  h.assert_equal(emit.sent_value(device, CPU), "43%")
  h.assert_equal(emit.sent_value(device, GPU), "6%")
  -- A forced emit (an answer, a rotation) carries the latest value anyway.
  local before = #device.emitted
  emit.rows(device, card("44%", "6%"), { reason = "answer" })
  h.assert_deep_equal(load_sent(device, before), { "44%", "6%" })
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
      emit.rows(device, card(high and "80%" or "50%", high and "70%" or "40%",
        high and 200 or 160))
      for j = before + 1, #device.emitted do
        local e = device.emitted[j]
        if e.capability == caps.LOAD_CPU then
          count.cpu = count.cpu + 1
          times.cpu[#times.cpu + 1] = t
        elseif e.capability == caps.LOAD_GPU then
          count.gpu = count.gpu + 1
        elseif e.capability == features.CAP_POWER_METER then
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
    emit.rows(device, card(DASH, "40%", 160))
    h.assert_deep_equal(load_sent(device, before), { DASH })
    advance(1)
    before = #device.emitted
    emit.rows(device, card("20%", "40%", 160))
    h.assert_deep_equal(load_sent(device, before), { "20%" })
    -- And a forced emit does not wait either.
    advance(1)
    before = #device.emitted
    emit.rows(device, card("90%", "10%", 50), { reason = "rotate" })
    h.assert_deep_equal(load_sent(device, before), { "90%", "10%" })
  end)
end

function T.test_a_profile_without_the_card_sends_nothing()
  local device = device_on(profiles.PC, "no-card")
  emit.rows(device, card("37%", "12%", 85))
  h.assert_deep_equal(load_sent(device), {})
  h.assert_nil(emit.sent_value(device, METER))
end

function T.test_a_pc_that_is_away_shows_dashes_on_the_card()
  local device = device_on(profiles.PC_LOAD, "away")
  emit.rows(device, card("37%", "12%", 85))
  local s = state.new()
  s.power_state = state.OFF
  local offline = rows.offline_rows(device, s)
  h.assert_equal(h.component_value(offline, "load", caps.LOAD_CPU, "usage"), DASH)
  h.assert_equal(h.component_value(offline, "load", caps.LOAD_GPU, "usage"), DASH)
  local before = #device.emitted
  rows.emit_offline(device, s)
  h.assert_deep_equal(load_sent(device, before), { DASH, DASH })
  h.assert_deep_equal(emit.sent_value(device, METER), { value = 0, unit = "W" })
  -- A PC that stays off costs nothing more.
  before = #device.emitted
  rows.emit_offline(device, s)
  h.assert_deep_equal(load_sent(device, before), {})
end

--------------------------------------------------------------------------------
-- the profiles
--------------------------------------------------------------------------------

function T.test_the_current_names_and_one_function_for_them()
  h.assert_equal(profiles.target(false, false, false), "pc.v21")
  h.assert_equal(profiles.target(false, true, false), "pc-battery.v21")
  h.assert_equal(profiles.target(true, false, false), "pc-server.v21")
  h.assert_equal(profiles.target(false, false, true), "pc-load.v21")
  h.assert_equal(profiles.target(false, true, true), "pc-battery-load.v21")
  h.assert_equal(profiles.target(true, false, true), "pc-server-load.v21")
  h.assert_equal(profiles.target(true, true, true), "pc-server-load.v21", "a server has no battery twin")
  for _, name in ipairs({ "pc-load.v21", "pc-battery-load.v21", "pc-server-load.v21" }) do
    h.assert_true(profiles.is_current(name), name)
    h.assert_true(profiles.load_of(name), name)
    h.assert_true(profiles.is_shipped(name), name)
  end
  h.assert_false(profiles.load_of("pc-battery.v21"))
  h.assert_nil(profiles.load_of("pc.v13"), "not current")
  h.assert_true(profiles.battery_of("pc-battery-load.v21"))
  h.assert_false(profiles.battery_of("pc-load.v21"))
  h.assert_nil(profiles.battery_of("pc-server-load.v21"))
  h.assert_true(profiles.is_server("pc-server-load.v21"))
  h.assert_equal(profiles.for_battery(true, true), "pc-battery-load.v21")
  h.assert_equal(profiles.for_platform("linux", false, false, true), "pc-server-load.v21")
end

function T.test_two_statuses_with_telemetry_add_the_card_and_two_without_take_it()
  for _, case in ipairs({
    { "pc.v21", "pc-load.v21" },
    { "pc-battery.v21", "pc-battery-load.v21" },
    { "pc-server.v21", "pc-server-load.v21" },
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
  local device = device_on("pc.v21", "flapping-load")
  for _, on in ipairs({ true, false, true, false, true }) do
    h.assert_nil(profiles.apply_load(device, on))
  end
  h.assert_equal(#device.metadata_updates, 0)
end

function T.test_battery_and_platform_moves_keep_the_card()
  profiles.reset()
  local device = device_on("pc-load.v21", "compose")
  profiles.apply_battery(device, true)
  h.assert_equal(profiles.apply_battery(device, true), "pc-battery-load.v21")
  profiles.apply_platform(device, "linux", false)
  h.assert_equal(profiles.apply_platform(device, "linux", false), "pc-server-load.v21")
  -- The way back lands on the battery half HAS_BATTERY says, card kept.
  profiles.apply_platform(device, "windows", false)
  h.assert_equal(profiles.apply_platform(device, "windows", false), "pc-battery-load.v21")
  -- And telemetry going off keeps the battery.
  profiles.apply_load(device, false)
  h.assert_equal(profiles.apply_load(device, false), "pc-battery.v21")
end

function T.test_a_poll_follows_telemetry_but_never_while_the_pc_is_away()
  profiles.reset()
  local device = device_on("pc.v21", "polled-load")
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
  h.assert_equal(poll.follow_battery(fake, device, on), "pc-load.v21")
  h.assert_equal(fake.timers[#fake.timers].name, "load-profile")
  -- No body says nothing: a push without one moves nothing.
  for _ = 1, 3 do
    h.assert_nil(poll.follow_battery(fake, device, nil))
  end
  -- An old client (no telemetry key) takes the card away again.
  local old = { protocol = 1, service_version = "v1.2.8" }
  h.assert_nil(poll.follow_battery(fake, device, old))
  h.assert_equal(poll.follow_battery(fake, device, old), "pc.v21")
  h.assert_deep_equal(device.metadata_updates, { { profile = "pc-load.v21" }, { profile = "pc.v21" } })
end

function T.test_a_v13_device_migrates_to_v19_and_keeps_its_halves()
  h.assert_false(profiles.is_current("pc.v13"))
  h.assert_true(profiles.is_shipped("pc.v13"), "v13 stays packaged")
  h.assert_equal(profiles.migration_for("pc.v13"), "pc.v21")
  h.assert_equal(profiles.migration_for("pc-battery.v13"), "pc-battery.v21")
  h.assert_equal(profiles.migration_for("pc.v13", true), "pc-battery.v21")
  -- A device whose statuses already settled on telemetry lands on the card.
  h.assert_equal(profiles.migration_for("pc.v13", false, true), "pc-load.v21")
  h.assert_equal(profiles.migration_for("pc-battery.v13", false, true), "pc-battery-load.v21")
  -- `ensure` moves it on the first init.
  for _, case in ipairs({ { "pc.v13", "pc.v21" }, { "pc-battery.v13", "pc-battery.v21" } }) do
    profiles.reset()
    local device = device_on(case[1], "v13-" .. case[1])
    h.assert_equal(profiles.ensure(device), case[2], case[1])
    h.assert_deep_equal(device.metadata_updates, { { profile = case[2] } }, case[1])
  end
end

function T.test_the_card_is_on_the_load_profiles_only()
  for _, name in ipairs({ "pc.v21", "pc-battery.v21", "pc-server.v21" }) do
    h.assert_nil(h.components_for(name).load, name)
  end
  -- The files: CPU, memory (#199), GPU, then #194's power meter - the main
  -- screen previews the first three rows. v20: no power text row beside the
  -- meter.
  local dir = h.SRC_DIR .. "/../profiles/"
  for _, file in ipairs({ "pc-load-v21.yml", "pc-battery-load-v21.yml", "pc-server-load-v21.yml" }) do
    local text = h.read_file(dir .. file):gsub("\r\n", "\n")
    h.assert_contains(text, "\n  - id: load\n    label: 사용률\n    capabilities:\n"
      .. "      - id: " .. caps.LOAD_CPU .. "\n        version: 1\n"
      .. "      - id: " .. caps.LOAD_MEM .. "\n        version: 1\n"
      .. "      - id: " .. caps.LOAD_GPU .. "\n        version: 1\n"
      .. "      - id: powerMeter\n        version: 1\n", file)
    h.assert_nil(text:find("pcpowerdraw", 1, true), file)
  end
  for _, file in ipairs({ "pc-v21.yml", "pc-battery-v21.yml", "pc-server-v21.yml", "pc-v13.yml" }) do
    h.assert_nil(h.read_file(dir .. file):find("id: load", 1, true), file)
  end
  -- #199: the published v20 cards stay as they shipped - no memory row.
  for _, file in ipairs({ "pc-load-v20.yml", "pc-battery-load-nogpu-v20.yml", "pc-server-load-nowatt-v20.yml" }) do
    local text = h.read_file(dir .. file)
    h.assert_true(text:find(caps.LOAD_CPU, 1, true) ~= nil, file)
    h.assert_nil(text:find(caps.LOAD_MEM, 1, true), file)
  end
end

function T.test_a_hub_without_the_new_definitions_still_loads_the_rest()
  local real = require "st.capabilities"
  local hub = setmetatable({}, {
    __index = function(_, id)
      if id == caps.LOAD_CPU or id == caps.LOAD_MEM or id == caps.LOAD_GPU then
        error("unknown capability " .. id)
      end
      return real[id]
    end,
  })
  local loaded, missing = caps.load(hub)
  table.sort(missing)
  local want = { caps.LOAD_CPU, caps.LOAD_MEM, caps.LOAD_GPU }
  table.sort(want)
  h.assert_deep_equal(missing, want)
  h.assert_true(loaded.command ~= nil and loaded.toast ~= nil)
  h.assert_nil(loaded.load_cpu)
  h.assert_nil(loaded.load_mem)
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
  -- No watts at all: no sum, and no power meter value - never a 0 that only
  -- means "not known" (#194 later).
  local r = features.load_readings(telemetry({ enabled = true, cpu_percent = 5 }))
  h.assert_nil(r.watts)
  h.assert_nil(features.power_meter_value(r.watts))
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
  -- CPU 20 % / 60 %, watts 120 / 160 on alternate polls, GPU 50 %: the CPU
  -- and meter rows change every poll.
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
  -- Three rows, one change each per 15 s: at most 12 a minute, 3 in any 10 s.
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
    h.assert_true(minute <= 12, "minute from " .. from .. ": " .. minute)
    h.assert_true(ten <= 3, "10 s from " .. from .. ": " .. ten)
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
    emit.rows(device, card("10%", "1%"))
    advance(30)
    local before = #device.emitted
    emit.rows(device, card("50%", "1%"))
    h.assert_deep_equal(load_sent(device, before), {}, "30 s is not enough at 60")
    advance(30)
    emit.rows(device, card("50%", "1%"))
    h.assert_deep_equal(load_sent(device, before), { "50%" })
    -- To "—" still at once.
    advance(1)
    before = #device.emitted
    emit.rows(device, card(DASH, "1%"))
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
    emit.rows(device, card("1%", "2%", 3))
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

--------------------------------------------------------------------------------
-- #194 later: a PC that cannot read its GPU or its watts has no such row
--------------------------------------------------------------------------------

-- The four shapes of a card, `profiles.CARD_ROWS` order, and their suffixes.
local SHAPES = {
  { hidden = {}, suffix = "" },
  { hidden = { gpu = true }, suffix = "-nogpu" },
  { hidden = { watts = true }, suffix = "-nowatt" },
  { hidden = { gpu = true, watts = true }, suffix = "-nogpu-nowatt" },
}
local BASES = { { false, false, "pc" }, { false, true, "pc-battery" }, { true, false, "pc-server" } }

local function fake_driver()
  local fake = { timers = {} }
  function fake:call_with_delay(delay, fn, name)
    self.timers[#self.timers + 1] = { delay = delay, fn = fn, name = name }
  end
  return fake
end

function T.test_four_cards_per_base_and_one_function_for_them()
  for _, base in ipairs(BASES) do
    for _, shape in ipairs(SHAPES) do
      local name = base[3] .. "-load" .. shape.suffix .. ".v21"
      h.assert_equal(profiles.target(base[1], base[2], true, shape.hidden), name)
      h.assert_true(profiles.is_current(name), name)
      h.assert_true(profiles.is_shipped(name), name)
      h.assert_nil(profiles.migration_for(name), name)
      h.assert_deep_equal(profiles.hidden_of(name), { gpu = shape.hidden.gpu == true,
        watts = shape.hidden.watts == true }, name)
      h.assert_equal(profiles.is_server(name), base[1], name)
      if not base[1] then
        h.assert_equal(profiles.battery_of(name), base[2], name)
      end
    end
  end
  h.assert_equal(profiles.target(true, true, true, { gpu = true }), "pc-server-load-nogpu.v21",
    "a server has no battery twin")
  h.assert_equal(profiles.target(false, false, false, { gpu = true, watts = true }), "pc.v21",
    "no card, no rows to hide")
  h.assert_nil(profiles.hidden_of("pc.v21"), "no card")
  h.assert_nil(profiles.hidden_of("pc-load-nowatt.v19"), "not current")
  h.assert_equal(#profiles.CURRENT_NAMES, #BASES * (1 + #SHAPES))
end

function T.test_a_card_file_is_the_full_card_less_its_hidden_rows()
  local dir = h.SRC_DIR .. "/../profiles/"
  local function card_of(text)
    local ids = {}
    local block = text:match("\n  %- id: load\n    label: 사용률\n    capabilities:\n(.-)\n  %- id: ")
      or text:match("\n  %- id: load\n    label: 사용률\n    capabilities:\n(.-)\npreferences:")
    for id in block:gmatch("%- id: (%S+)") do
      ids[#ids + 1] = id
    end
    return ids
  end
  for _, base in ipairs(BASES) do
    local full = h.read_file(dir .. base[3] .. "-load-v21.yml"):gsub("\r\n", "\n")
    for _, shape in ipairs(SHAPES) do
      local file = base[3] .. "-load" .. shape.suffix .. "-v21.yml"
      local text = h.read_file(dir .. file):gsub("\r\n", "\n")
      -- #199: memory on every card, second.
      local want = { caps.LOAD_CPU, caps.LOAD_MEM }
      if not shape.hidden.gpu then
        want[#want + 1] = caps.LOAD_GPU
      end
      if not shape.hidden.watts then
        want[#want + 1] = features.CAP_POWER_METER
      end
      h.assert_deep_equal(card_of(text), want, file)
      -- Outside the card, the full card's file.
      local function rest(t)
        return (t:gsub("\n  %- id: load\n.-\n(  %- id: )", "\n%1", 1):gsub("^.-\ncomponents:\n", ""))
      end
      if not base[1] then
        h.assert_equal(rest(text), rest(full), file)
      end
    end
  end
end

function T.test_card_rows_readable_takes_the_flags_else_a_figure()
  local function votes(t)
    return features.card_rows_readable(telemetry(t))
  end
  h.assert_deep_equal(votes({ enabled = true, cpu_percent = 5, gpu_readable = true, watts_readable = false }),
    { gpu = true, watts = false })
  -- This host: RAPL watts, no GPU.
  h.assert_deep_equal(votes({ enabled = true, cpu_percent = 5, cpu_watts = 20, gpu_readable = false,
    watts_readable = true }), { gpu = false, watts = true })
  -- A v1.3.0 release candidate sends no flags: a figure says yes, none is no
  -- evidence - such a PC is never hidden.
  h.assert_deep_equal(votes({ enabled = true, gpu_percent = 3, gpu_watts = 80 }), { gpu = true, watts = true })
  h.assert_deep_equal(votes({ enabled = true, cpu_percent = 5 }), {})
  -- Telemetry off, an old client, nothing: no vote.
  h.assert_deep_equal(votes({ enabled = false, gpu_readable = false, watts_readable = false }), {})
  h.assert_deep_equal(features.card_rows_readable({ protocol = 1, service_version = "v1.2.8" }), {})
  h.assert_deep_equal(features.card_rows_readable(nil), {})
end

function T.test_a_row_goes_after_the_window_and_comes_back_on_two_statuses()
  for _, base in ipairs(BASES) do
    for _, row in ipairs({ { key = "gpu", suffix = "-nogpu", field = fields.NO_GPU },
        { key = "watts", suffix = "-nowatt", field = fields.NO_WATTS } }) do
      profiles.reset()
      local full = base[3] .. "-load.v21"
      local less = base[3] .. "-load" .. row.suffix .. ".v21"
      local device = device_on(full, "rows-" .. less)
      local function vote(readable, at)
        return profiles.apply_rows(device, { [row.key] = readable }, at)
      end
      local t = 1000
      h.assert_nil(vote(false, t), less .. ": one status is not enough")
      h.assert_nil(vote(false, t + 15), "nor two inside the window")
      h.assert_nil(vote(false, t + profiles.ROW_OFF_SECONDS - 1))
      h.assert_equal(vote(false, t + profiles.ROW_OFF_SECONDS), less, full)
      h.assert_deep_equal(device.metadata_updates, { { profile = less } }, full)
      h.assert_true(device:get_field(row.field), "remembered")
      h.assert_nil(vote(false, t + 400), "settled")
      -- The row is readable again (a GPU driver loaded late, a new client):
      -- two statuses.
      h.assert_nil(vote(true, t + 410))
      h.assert_equal(vote(true, t + 425), full, less .. " back")
      h.assert_false(device:get_field(row.field))
      h.assert_equal(#device.metadata_updates, 2)
    end
  end
end

function T.test_both_rows_settling_on_one_status_make_one_move()
  profiles.reset()
  local device = device_on("pc-load.v21", "rows-both")
  local none = { gpu = false, watts = false }
  h.assert_nil(profiles.apply_rows(device, none, 1000))
  h.assert_equal(profiles.apply_rows(device, none, 1000 + profiles.ROW_OFF_SECONDS), "pc-load-nogpu-nowatt.v21")
  h.assert_deep_equal(device.metadata_updates, { { profile = "pc-load-nogpu-nowatt.v21" } })
  h.assert_deep_equal(profiles.card_hidden(device), { gpu = true, watts = true })
end

function T.test_a_row_keeps_counting_while_the_other_moves()
  profiles.reset()
  local device = device_on("pc-server-load.v21", "rows-staggered")
  local t = 1000
  -- The GPU says no from the start, the watts a minute later.
  h.assert_nil(profiles.apply_rows(device, { gpu = false, watts = true }, t))
  h.assert_nil(profiles.apply_rows(device, { gpu = false, watts = false }, t + 60))
  h.assert_equal(profiles.apply_rows(device, { gpu = false, watts = false }, t + 180), "pc-server-load-nogpu.v21")
  -- The watts' count survived the move: their window ends at t + 240.
  h.assert_nil(profiles.apply_rows(device, { gpu = false, watts = false }, t + 225))
  h.assert_equal(profiles.apply_rows(device, { gpu = false, watts = false }, t + 240),
    "pc-server-load-nogpu-nowatt.v21")
  h.assert_equal(#device.metadata_updates, 2)
end

function T.test_rows_that_come_and_go_move_nothing()
  profiles.reset()
  local device = device_on("pc-load.v21", "intermittent")
  local t = 1000
  -- A client without the flags: a figure in some statuses, none in others.
  -- None is no vote, so this PC keeps its rows however long it goes on.
  for i = 1, 40 do
    local some = i % 3 == 0 or nil
    h.assert_nil(profiles.apply_rows(device, { gpu = some, watts = some }, t + i * 15))
  end
  -- A flag false, then true before the window is over (a service that has
  -- just started): nothing, twice.
  for _, readable in ipairs({ false, false, false, true, false, false, true }) do
    t = t + 30
    h.assert_nil(profiles.apply_rows(device, { gpu = readable, watts = readable }, t))
  end
  h.assert_equal(#device.metadata_updates, 0)
  -- On a card without the rows, one stray true among falses does nothing
  -- either.
  profiles.reset()
  device = device_on("pc-load-nogpu-nowatt.v21", "intermittent-back")
  for _, readable in ipairs({ true, false, true, false, true, false }) do
    t = t + 15
    h.assert_nil(profiles.apply_rows(device, { gpu = readable, watts = readable }, t))
  end
  h.assert_equal(#device.metadata_updates, 0)
  -- And a device without the card is never asked about its rows.
  profiles.reset()
  device = device_on("pc.v21", "no-card-rows")
  for i = 1, 20 do
    h.assert_nil(profiles.apply_rows(device, { gpu = false, watts = false }, t + i * 60))
  end
  h.assert_equal(#device.metadata_updates, 0)
  h.assert_deep_equal(profiles.card_hidden(device), { gpu = false, watts = false }, "no card, nothing learnt")
end

function T.test_the_other_moves_keep_the_card_shape()
  profiles.reset()
  local device = device_on("pc-load-nogpu-nowatt.v21", "shape-compose")
  device:set_field(fields.NO_GPU, true)
  device:set_field(fields.NO_WATTS, true)
  profiles.apply_battery(device, true)
  h.assert_equal(profiles.apply_battery(device, true), "pc-battery-load-nogpu-nowatt.v21")
  profiles.apply_platform(device, "linux", false)
  h.assert_equal(profiles.apply_platform(device, "linux", false), "pc-server-load-nogpu-nowatt.v21")
  profiles.apply_platform(device, "windows", false)
  h.assert_equal(profiles.apply_platform(device, "windows", false), "pc-battery-load-nogpu-nowatt.v21")
  -- Telemetry off and on again: the card comes back in the settled shape.
  profiles.apply_load(device, false)
  h.assert_equal(profiles.apply_load(device, false), "pc-battery.v21")
  profiles.apply_load(device, true)
  h.assert_equal(profiles.apply_load(device, true), "pc-battery-load-nogpu-nowatt.v21")
  -- A v19 card lands in the shape its name and fields say on `ensure`.
  for _, case in ipairs({
    { "pc-load-nowatt.v19", {}, "pc-load-nowatt.v21" },
    { "pc-server-load.v19", { [fields.NO_GPU] = true }, "pc-server-load-nogpu.v21" },
    { "pc-load-nowatt.v19", { [fields.NO_GPU] = true }, "pc-load-nogpu-nowatt.v21" },
    { "pc-load.v18", { [fields.NO_WATTS] = true }, "pc-load-nowatt.v21" },
  }) do
    profiles.reset()
    local old = device_on(case[1], "shape-" .. case[3])
    for k, v in pairs(case[2]) do
      old:set_field(k, v)
    end
    h.assert_equal(profiles.ensure(old), case[3], case[1])
  end
end

function T.test_a_card_never_sends_a_row_it_leaves_out()
  for _, case in ipairs({
    { "pc-load-nogpu.v21", { "37%", "1%" }, true },
    { "pc-load-nowatt.v21", { "37%", "12%", "1%", "2%" }, false },
    { "pc-server-load-nogpu-nowatt.v21", { "37%", "1%" }, false },
  }) do
    local device = device_on(case[1], "leaves-" .. case[1])
    emit.rows(device, card("37%", "12%", 85))
    emit.rows(device, card("1%", "2%", 3), { reason = "answer" })
    local meter = false
    for _, e in ipairs(device.emitted) do
      if e.capability == features.CAP_POWER_METER then
        meter = true
      end
    end
    h.assert_deep_equal(load_sent(device), case[2], case[1])
    h.assert_equal(meter, case[3], case[1] .. " meter")
  end
  -- The PC going off: no dash on a hidden GPU row, no 0 W on a hidden meter.
  local device = device_on("pc-load-nogpu-nowatt.v21", "leaves-offline")
  local s = state.new()
  s.power_state = state.OFF
  rows.emit_offline(device, s)
  for _, e in ipairs(device.emitted) do
    h.assert_true(e.capability ~= caps.LOAD_GPU and e.capability ~= features.CAP_POWER_METER,
      tostring(e.capability))
  end
end

function T.test_the_meter_is_never_a_placeholder_zero()
  -- A status without watts: the meter says nothing.
  local events = features.load_events(telemetry({ enabled = true, cpu_percent = 5, watts_readable = false }))
  h.assert_equal(#events, 3)
  h.assert_nil(h.component_value(events, "load", features.CAP_POWER_METER, "power"))
  -- Nor before the first status.
  local initial = state.initial_rows("ko", nil, nil, nil)
  h.assert_nil(h.component_value(initial, "load", features.CAP_POWER_METER, "power"))
  -- The app not answering: the PC may be busy, the meter keeps its reading.
  local device = device_on(profiles.PC_LOAD, "meter-unknown")
  local s = state.new()
  s.power_state = state.ON
  s.app_down = true
  h.assert_nil(h.component_value(rows.offline_rows(device, s), "load", features.CAP_POWER_METER, "power"))
  -- Off, asleep, hibernated: 0 W is what the CPU and GPU draw.
  for _, p in ipairs({ state.OFF, state.SLEEPING, state.HIBERNATED }) do
    s = state.new()
    s.power_state = p
    h.assert_deep_equal(h.component_value(rows.offline_rows(device, s), "load", features.CAP_POWER_METER, "power"),
      { value = 0, unit = "W" }, p)
  end
end

function T.test_polls_of_a_server_without_a_gpu_hide_its_gpu_row()
  -- This host: a Linux server that reads CPU watts (RAPL) and no GPU.
  profiles.reset()
  local device = pc_on(device_on(profiles.SERVER_LOAD, "polled-nogpu"))
  device:set_field(fields.ROWS_PAINTED, poll.ROWS_VERSION)
  local server = telemetry({ enabled = true, cpu_percent = 30, cpu_watts = 25, gpu_readable = false,
    watts_readable = true }, { platform = "linux" })
  -- Two minutes of polls: a dash on the GPU row, the meter reads, and still
  -- the full card (the window is not over).
  run_polls(device, 15, 120, function() return server end)
  h.assert_equal(emit.sent_value(device, GPU), DASH)
  h.assert_deep_equal(emit.sent_value(device, METER), { value = 25, unit = "W" })
  h.assert_equal(#device.metadata_updates, 0)
  -- Then the window ends on a later poll and the card loses the GPU row.
  local fake = fake_driver()
  local moved
  with_clock(function(advance)
    for _ = 1, 20 do
      moved = poll.follow_battery(fake, device, server)
      if moved then
        break
      end
      advance(15)
    end
  end)
  h.assert_equal(moved, "pc-server-load-nogpu.v21")
  h.assert_equal(fake.timers[#fake.timers].name, "rows-profile")
  -- A PC that is away votes nothing, either way.
  local s = state.new()
  s.power_state = state.OFF
  fields.set_state(device, s)
  local gpu = telemetry({ enabled = true, cpu_percent = 30, gpu_percent = 9, cpu_watts = 25, gpu_readable = true,
    watts_readable = true }, { platform = "linux" })
  for _ = 1, 3 do
    h.assert_nil(poll.follow_battery(fake, device, gpu))
  end
  -- Back on with a GPU read: two statuses bring the row back.
  pc_on(device)
  h.assert_nil(poll.follow_battery(fake, device, gpu))
  h.assert_equal(poll.follow_battery(fake, device, gpu), "pc-server-load.v21")
  h.assert_deep_equal(device.metadata_updates,
    { { profile = "pc-server-load-nogpu.v21" }, { profile = "pc-server-load.v21" } })
end

return T
