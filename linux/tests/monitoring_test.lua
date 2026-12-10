local source = assert(arg[1], "pass the built Linux driver's src directory")
package.path = source .. "/?.lua;" .. package.path

package.preload["model.status_base"] = function()
  return {
    apply_status = function() return {{cap = "switch", attr = "switch", value = "on"}} end,
    initial_rows = function() return {} end,
    attributes_used = function() return {} end,
  }
end

local status = require "model.status"
local monitoring = require "linux_monitoring"
local namespace = monitoring.MODE_CAPABILITY:match("^(.-%.)")
local events = status.apply_status({}, {
  platform = "linux", mode_result = "none",
  trends = {cpu = "42", gpu = "17", cpuPower = "26", power = "52"},
}, {})
local expected = {
  pclinuxcpuusage = "42", pclinuxgpuusage = "17",
  pclinuxcpupower = "26", pclinuxgpupower = "52", pclinuxmode = "none",
}
local mapped = {}
for _, event in ipairs(events) do mapped[event.cap] = event.value end
assert(mapped.switch == "on")
for id, value in pairs(expected) do assert(mapped[namespace .. id] == value, id) end
assert(#status.apply_status({}, {}, {}) == 1)

local requests, replies = {}, {}
package.loaded.client = { request = function(_, request)
  requests[#requests + 1] = request
  return true, { accepted = request.body.value == "ai" }
end }
package.loaded["device.emit"] = { rows = function(_, records)
  replies[#replies + 1] = records[1].value
end }
local handler = monitoring.handlers({[monitoring.MODE_CAPABILITY] = {}}).selectMode
handler(nil, {}, { args = { target = "ai" } })
handler(nil, {}, { args = { target = "desktop" } })
handler(nil, {}, { args = { target = "/bin/sh" } })
assert(#requests == 2 and requests[1].body.command == "mode" and requests[1].body.value == "ai")
assert(requests[2].body.value == "desktop")
assert(replies[1] == "aiSent" and replies[2] == "failed")
print("Linux driver: four readings and mode command routing passed")
