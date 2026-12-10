local monitoring = {}

local metrics = {
  cpu = "pclinuxcpuusage",
  gpu = "pclinuxgpuusage",
  cpuPower = "pclinuxcpupower",
  power = "pclinuxgpupower",
}

local namespace = "__LINUX_NAMESPACE__."
local mode_capability = namespace .. "pclinuxmode"

function monitoring.append_readings(records, trends)
  for key, capability in pairs(metrics) do
    local value = type(trends) == "table" and trends[key]
    records[#records + 1] = {
      cap = namespace .. capability,
      attr = "reading",
      value = type(value) == "string" and value ~= "" and value or "—",
    }
  end
  return records
end

function monitoring.append_status(records, body)
  if type(body) ~= "table" or body.platform ~= "linux" then return records end
  records[#records + 1] = { cap = mode_capability, attr = "result", value = body.mode_result or "none" }
  return monitoring.append_readings(records, body.trends)
end

function monitoring.attributes_used(attributes)
  attributes[mode_capability] = { result = true }
  for _, capability in pairs(metrics) do
    attributes[namespace .. capability] = { reading = true }
  end
  return attributes
end

function monitoring.handlers(capabilities)
  if not capabilities[mode_capability] then
    return
  end
  local client = require "client"
  local emit = require "device.emit"
  return {
    selectMode = function(_, device, command)
      local target = (command.args or {}).target
      if target ~= "ai" and target ~= "desktop" then return end
      local ok, body = client.request(device, {
        method = "POST",
        path = "/command",
        body = { command = "mode", value = target },
      })
      local result = ok and body and body.accepted == true and target .. "Sent" or "failed"
      emit.rows(device, { { cap = mode_capability, attr = "result", value = result } }, { reason = "answer" })
    end,
  }
end

monitoring.MODE_CAPABILITY = mode_capability
return monitoring
