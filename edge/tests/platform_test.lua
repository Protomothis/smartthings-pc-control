-- #185: the headless Linux client. A status (and the SSDP description) says
-- `platform`; "linux" puts the device on the server profile, anything else -
-- a missing key included - is Windows and leaves it where it is. A Linux
-- client that lists desktop features (`lock`/`awake`, a graphical session,
-- idea from #187) belongs on the desktop profile, and stays there.

local h = require "helpers"
local caps = require "caps"
local commands = require "model.commands"
local discovery = require "discovery"
local emit = require "device.emit"
local features = require "features"
local fields = require "device.fields"
local poll = require "poll"
local profiles = require "profiles"
local state = require "state"
local status = require "model.status"

local T = {}

local function body(platform, extra)
  local b = { protocol = 1, service_version = "v1.3.0", features = {} }
  b.platform = platform
  for k, v in pairs(extra or {}) do
    b[k] = v
  end
  return b
end

local function device_on(name, id)
  local device = h.fake_device({ ipAddress = "192.168.1.30", secret = "s" })
  device.id = id or ("platform-" .. name)
  device:set_field(fields.PROFILE_NAME, name)
  device.profile = { id = name, name = name, components = h.components_for(name) }
  return device
end

function T.test_the_platform_a_body_names_and_windows_without_one()
  for _, case in ipairs({
    { nil, "windows" },
    { {}, "windows" },
    { body(nil), "windows" },
    { body(""), "windows" },
    { body(42), "windows" },
    { body("windows"), "windows" },
    { body("linux"), "linux" },
  }) do
    h.assert_equal(features.platform(case[1]), case[2], tostring(case[1] and case[1].platform))
  end
  h.assert_equal(profiles.for_platform("linux"), "pc-server.v21")
  h.assert_equal(profiles.for_platform("windows", true), "pc-battery.v21")
  h.assert_equal(profiles.for_platform(features.platform(nil)), "pc.v21")
end

function T.test_two_linux_statuses_move_a_desktop_profile_to_the_server_one()
  for _, name in ipairs({ "pc.v21", "pc-battery.v21" }) do
    profiles.reset()
    local device = device_on(name)
    h.assert_nil(profiles.apply_platform(device, "linux"), name .. ": one status is not enough")
    h.assert_equal(profiles.apply_platform(device, "linux"), "pc-server.v21", name)
    h.assert_deep_equal(device.metadata_updates, { { profile = "pc-server.v21" } }, name)
    h.assert_equal(device:get_field(fields.PROFILE_NAME), "pc-server.v21", name .. " remembered")
    -- Settled: more of the same asks for nothing.
    h.assert_nil(profiles.apply_platform(device, "linux"))
    h.assert_equal(#device.metadata_updates, 1)
  end
end

function T.test_a_windows_device_is_never_moved()
  -- A Windows service, and one too old to send `platform` at all.
  for _, name in ipairs({ "pc.v21", "pc-battery.v21" }) do
    for _, platform in ipairs({ "windows", features.platform({}) }) do
      profiles.reset()
      local device = device_on(name)
      for _ = 1, 4 do
        h.assert_nil(profiles.apply_platform(device, platform), name .. " " .. platform)
      end
      h.assert_equal(#device.metadata_updates, 0, name .. " " .. platform)
    end
  end
end

function T.test_a_flapping_platform_moves_nothing_and_a_server_stays_put()
  profiles.reset()
  local device = device_on("pc.v21", "flapping")
  for _, platform in ipairs({ "linux", "windows", "linux", "windows", "linux" }) do
    h.assert_nil(profiles.apply_platform(device, platform))
  end
  h.assert_equal(#device.metadata_updates, 0)

  -- On the server profile: a battery reading moves nothing (no battery twin),
  -- and neither does a lone status that says otherwise between linux ones.
  profiles.reset()
  local server = device_on("pc-server.v21", "server")
  for _ = 1, 3 do
    h.assert_nil(profiles.apply_battery(server, true))
  end
  for _, platform in ipairs({ "linux", "windows", "linux", "windows", "linux" }) do
    h.assert_nil(profiles.apply_platform(server, platform))
  end
  h.assert_equal(#server.metadata_updates, 0)
end

function T.test_an_old_or_rolled_back_profile_is_left_to_ensure()
  -- edge 1.2.1's rollback names and the frozen v1/v10 ones migrate first, as
  -- before; only then does the platform move the device.
  for _, name in ipairs({ "pc.v1", "pc-tv-battery.v10", "pc-watch.v16", "pc-monitor-watch-battery.v15" }) do
    profiles.reset()
    local device = device_on(name, "old-" .. name)
    profiles.apply_platform(device, "linux")
    h.assert_nil(profiles.apply_platform(device, "linux"), name)
    h.assert_equal(#device.metadata_updates, 0, name)
    h.assert_true(profiles.is_current(profiles.ensure(device)), name .. " still migrates")
    profiles.apply_platform(device, "linux")
    h.assert_equal(profiles.apply_platform(device, "linux"), "pc-server.v21", name)
  end
  -- The server name itself is current: nothing to migrate.
  h.assert_nil(profiles.migration_for(profiles.SERVER))
end

function T.test_a_poll_follows_the_platform_and_repaints_after()
  profiles.reset()
  local device = device_on("pc.v21", "polled-server")
  local fake = { timers = {} }
  function fake:call_with_delay(delay, fn, name)
    self.timers[#self.timers + 1] = { delay = delay, fn = fn, name = name }
  end
  local linux = body("linux", { battery = { present = true, percent = 80, ac = true } })
  h.assert_nil(poll.follow_battery(fake, device, linux))
  h.assert_equal(poll.follow_battery(fake, device, linux), "pc-server.v21")
  h.assert_equal(#fake.timers, 1)
  h.assert_equal(fake.timers[1].name, "platform-profile")
  -- No body is no word on the platform: a push without one moves nothing.
  for _ = 1, 3 do
    h.assert_nil(poll.follow_battery(fake, device, nil))
  end
  h.assert_deep_equal(device.metadata_updates, { { profile = "pc-server.v21" } })
end

function T.test_the_server_profile_gets_only_its_own_rows()
  profiles.reset()
  local device = device_on("pc-server.v21", "server-rows")
  local s = state.new(state.ON)
  features.remember(s, body("linux"))
  local records = state.apply_status(s, body("linux", {
    session = { exposed = true, locked = false, user = "root" },
    audio = { available = true, volume = 10, muted = false },
  }), { lang = "ko" })
  for _, e in ipairs(status.initial_rows("ko", "v1.3.0", nil)) do
    records[#records + 1] = e
  end
  emit.rows(device, records)
  local allowed = {}
  for _, id in ipairs(profiles.SERVER_MAIN) do
    allowed[id] = true
  end
  local sent = h.emitted(device)
  h.assert_true(#sent > 0, "the server rows still go out")
  for _, e in ipairs(sent) do
    h.assert_nil(e.component, "no component on the server profile: " .. tostring(e.cap))
    h.assert_true(allowed[e.cap] == true, tostring(e.cap) .. "." .. tostring(e.attr) .. " is not on the server profile")
  end
  h.assert_equal(h.event_value(sent, caps.POWER_STATE, "powerState"), "on")
  -- A desktop device still gets the same records in full.
  local desktop = device_on("pc.v21", "desktop-rows")
  emit.rows(desktop, records)
  h.assert_true(h.has_capability(h.emitted(desktop), caps.SESSION))
  h.assert_true(h.has_capability(h.emitted(desktop), "audioVolume"))
end

function T.test_the_server_menu_has_no_lock_or_screen()
  local function menu(platform, listed)
    local s = state.new(state.ON)
    features.remember(s, body(platform, { features = listed or {} }))
    return commands.supported_commands(s)
  end
  -- #191: sleep only where the client lists it (logind allows it). The rc2
  -- server with both masked showed both.
  h.assert_deep_equal(menu("linux"), { "wake", "restart", "shutdown" })
  h.assert_deep_equal(menu("linux", { "suspend" }), { "wake", "suspend", "restart", "shutdown" })
  h.assert_deep_equal(menu("linux", { "suspend", "hibernate" }),
    { "wake", "suspend", "hibernate", "restart", "shutdown" })
  h.assert_deep_equal(menu("windows"), commands.EXECUTE_KEYS)
  h.assert_deep_equal(menu(nil), commands.EXECUTE_KEYS)
  -- A repaint from the last status says the same.
  h.assert_deep_equal(h.event_value(status.initial_rows("ko", "v1.3.0", body("linux")),
    caps.COMMAND, "supportedCommands"), menu("linux"))
end

function T.test_a_server_refuses_what_its_features_lack()
  -- The existing guard: a v1.3.0 service that lists none of the desktop
  -- features gets "이 PC에서 지원 안 함" / "미디어 제어 꺼짐", not a request.
  local s = state.new(state.ON)
  features.remember(s, body("linux"))
  h.assert_equal(features.refusal(s.extras, "preset"), "feature_missing")
  h.assert_equal(features.refusal(s.extras, "awake"), "feature_missing")
  h.assert_equal(features.refusal(s.extras, nil, features.NOTIFY), "feature_missing")
  h.assert_equal(features.refusal(s.extras, "volume"), "media_disabled")
  h.assert_nil(features.refusal(s.extras, "shutdown"))
end

local DESKTOP_FEATURES = { "awake", "lock" }

local function desktop_body(extra)
  local b = body("linux", extra)
  b.features = DESKTOP_FEATURES
  return b
end

function T.test_desktop_features_are_lock_or_awake()
  h.assert_true(features.offers_desktop(desktop_body()))
  h.assert_true(features.offers_desktop(body("linux", { features = { "lock" } })))
  h.assert_true(features.offers_desktop(body("linux", { features = { "awake" } })))
  h.assert_false(features.offers_desktop(body("linux")))
  h.assert_false(features.offers_desktop(body("linux", { features = { "battery" } })))
  -- A service older than v1.2.0 sends no `features` at all.
  h.assert_false(features.offers_desktop({ platform = "linux" }))
  h.assert_false(features.offers_desktop(nil))
  h.assert_equal(profiles.for_platform("linux", false, true), "pc.v21")
  h.assert_equal(profiles.for_platform("linux", true, true), "pc-battery.v21")
end

function T.test_a_linux_desktop_is_never_moved_to_the_server_profile()
  for _, name in ipairs({ "pc.v21", "pc-battery.v21" }) do
    profiles.reset()
    local device = device_on(name, "linux-desktop-" .. name)
    for _ = 1, 4 do
      h.assert_nil(profiles.apply_platform(device, "linux", true), name)
    end
    h.assert_equal(#device.metadata_updates, 0, name)
    h.assert_true(profiles.is_linux_desktop(device), name .. " remembered")
    -- Logged out (no features): still a desktop, not a server.
    for _ = 1, 4 do
      h.assert_nil(profiles.apply_platform(device, "linux", false), name .. " logged out")
    end
    h.assert_equal(#device.metadata_updates, 0, name .. " logged out")
  end
end

function T.test_two_linux_desktop_statuses_bring_a_server_device_back()
  -- SSDP put it on the server profile (the description has no features);
  -- the first desktop statuses move it to the desktop half HAS_BATTERY says.
  for _, case in ipairs({ { false, "pc.v21" }, { true, "pc-battery.v21" } }) do
    profiles.reset()
    local device = device_on("pc-server.v21", "back-" .. tostring(case[1]))
    device:set_field(fields.HAS_BATTERY, case[1])
    h.assert_nil(profiles.apply_platform(device, "linux", true), "one status is not enough")
    h.assert_equal(profiles.apply_platform(device, "linux", true), case[2])
    h.assert_deep_equal(device.metadata_updates, { { profile = case[2] } })
    -- Settled, also once it reports no features.
    for _ = 1, 3 do
      h.assert_nil(profiles.apply_platform(device, "linux", false))
    end
    h.assert_equal(#device.metadata_updates, 1)
  end
end

function T.test_a_headless_linux_still_moves_and_a_lone_desktop_status_flips_it()
  -- Two headless statuses in a row still move a desktop device; a desktop
  -- status between them resets the count and marks it a desktop for good.
  profiles.reset()
  local device = device_on("pc.v21", "headless-then-desktop")
  h.assert_nil(profiles.apply_platform(device, "linux", false))
  h.assert_nil(profiles.apply_platform(device, "linux", true))
  for _ = 1, 3 do
    h.assert_nil(profiles.apply_platform(device, "linux", false))
  end
  h.assert_equal(#device.metadata_updates, 0)

  profiles.reset()
  local server = device_on("pc.v21", "plain-headless")
  profiles.apply_platform(server, "linux", false)
  h.assert_equal(profiles.apply_platform(server, "linux", false), "pc-server.v21")
  h.assert_false(profiles.is_linux_desktop(server))
end

function T.test_a_poll_follows_a_linux_desktop_back_to_the_desktop_profile()
  profiles.reset()
  local device = device_on("pc-server.v21", "polled-desktop")
  local fake = { timers = {} }
  function fake:call_with_delay(delay, fn, name)
    self.timers[#self.timers + 1] = { delay = delay, fn = fn, name = name }
  end
  h.assert_nil(poll.follow_battery(fake, device, desktop_body()))
  h.assert_equal(poll.follow_battery(fake, device, desktop_body()), "pc.v21")
  h.assert_equal(fake.timers[1].name, "platform-profile")
  -- Logged out afterwards: no move back.
  for _ = 1, 3 do
    h.assert_nil(poll.follow_battery(fake, device, body("linux")))
  end
  h.assert_deep_equal(device.metadata_updates, { { profile = "pc.v21" } })
end

function T.test_a_linux_desktop_menu_keeps_lock_but_not_the_screen()
  local s = state.new(state.ON)
  features.remember(s, desktop_body())
  h.assert_deep_equal(commands.supported_commands(s), { "wake", "restart", "shutdown", "lock" })
  h.assert_deep_equal(h.event_value(status.initial_rows("ko", "v1.3.0", desktop_body()),
    caps.COMMAND, "supportedCommands"), commands.supported_commands(s))
  -- A Windows service never lists lock and keeps it.
  local w = state.new(state.ON)
  features.remember(w, body("windows", { features = { "awake" } }))
  h.assert_deep_equal(commands.supported_commands(w), commands.EXECUTE_KEYS)
end

function T.test_a_linux_desktop_refuses_what_its_features_lack()
  -- Keep-awake goes out; media, presets and PC notifications are refused by
  -- the existing guard instead of being sent.
  local s = state.new(state.ON)
  features.remember(s, desktop_body())
  h.assert_nil(features.refusal(s.extras, "awake"))
  h.assert_nil(features.refusal(s.extras, "awakeoff"))
  h.assert_nil(features.refusal(s.extras, "lock"))
  h.assert_equal(features.refusal(s.extras, "preset"), "feature_missing")
  h.assert_equal(features.refusal(s.extras, nil, features.NOTIFY), "feature_missing")
  h.assert_equal(features.refusal(s.extras, "volume"), "media_disabled")
  h.assert_equal(features.refusal(s.extras, "playpause"), "media_disabled")
end

function T.test_a_linux_description_creates_the_device_on_the_server_profile()
  local created = {}
  local fake = {}
  function fake:try_create_device(spec)
    created[#created + 1] = spec
    return true
  end
  discovery.create(fake, { ip = "192.168.1.30", hostname = "pve", machine_id = "linux-guid", platform = "linux" })
  discovery.create(fake, { ip = "192.168.1.31", hostname = "DESKTOP", machine_id = "win-guid" })
  h.assert_equal(created[1].profile, "pc-server.v21")
  h.assert_equal(created[2].profile, "pc.v21")
  h.assert_equal(discovery.created_profile("pc-control-linux-guid"), "pc-server.v21")
  h.assert_equal(discovery.created_profile("pc-control-win-guid"), "pc.v21")
  h.assert_nil(discovery.created_profile("pc-control-nobody"))
  discovery.take("pc-control-linux-guid")
  discovery.take("pc-control-win-guid")
end

return T
