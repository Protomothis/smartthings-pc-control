#!/usr/bin/env node
"use strict";

const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { execFileSync } = require("node:child_process");

const edge = path.resolve(__dirname, "../../edge");
const metrics = [
  ["pcLinuxCpuUsage", "CPU 사용률 (%)"],
  ["pcLinuxGpuUsage", "GPU 사용률 (%)"],
  ["pcLinuxCpuPower", "CPU 패키지 전력 (W)"],
  ["pcLinuxGpuPower", "GPU 전력 (W)"],
];
const modeName = "pcLinuxMode";
const channelName = "SmartThings PC Control for Linux";
const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const stateLabels = {
  none: "모드 선택… (Select mode)",
  aiSent: "AI 모드 실행 요청됨 (AI requested)",
  desktopSent: "데스크톱 모드 실행 요청됨 (Desktop requested)",
  failed: "요청 실패 · PC 스크립트 설정 확인 (Check PC script settings)",
};

function cli(args) {
  return JSON.parse(execFileSync("smartthings", [...args, "--json"], {
    encoding: "utf8", stdio: ["inherit", "pipe", "inherit"],
  }));
}

function definition(name, attribute, schema, commands = {}) {
  return {
    name, attributes: { [attribute]: {
      schema: {
        type: "object", properties: { value: schema },
        required: ["value"], additionalProperties: false,
      },
      enumCommands: [],
    } }, commands,
  };
}

function presentation(detail) {
  return { dashboard: { states: [], actions: [] }, detailView: [detail],
    automation: { conditions: [], actions: [] } };
}

function documents() {
  const choices = Object.entries({ ai: "AI 모드 (AI)", desktop: "데스크톱 모드 (Desktop)" });
  const entries = metrics.map(([name, label]) => [
    definition(name, "reading", { type: "string", maxLength: 96 }),
    presentation({ label, displayType: "state", state: { label: "{{reading.value}}" } }),
  ]);
  entries.push([
    definition(modeName, "result", { type: "string", enum: Object.keys(stateLabels) }, {
      selectMode: {
        name: "selectMode",
        arguments: [{ name: "target", optional: false, schema: { type: "string", enum: ["ai", "desktop"] } }],
      },
    }),
    presentation({
      label: "PC 모드 (PC mode)", displayType: "list",
      list: {
        command: { name: "selectMode",
          alternatives: choices.map(([key, value]) => ({ key, value, type: "active" })) },
        state: { value: "result.value",
          alternatives: Object.entries(stateLabels).map(([key, value]) => ({ key, value, type: "inactive" })) },
      },
    }),
  ]);
  return entries;
}

function register(namespace, directory) {
  const known = namespace ? cli(["capabilities", "-n", namespace]) : [];
  for (const [spec, view] of documents()) {
    const shortName = spec.name.toLowerCase();
    const specFile = path.join(directory, shortName + ".json");
    const viewFile = path.join(directory, shortName + "-view.json");
    fs.writeFileSync(specFile, JSON.stringify(spec));
    let existing = known.find(cap => cap.id === namespace + "." + shortName && cap.version === 1);
    if (!existing) {
      const scope = namespace ? ["-n", namespace] : [];
      existing = cli(["capabilities:create", ...scope, "-i", specFile]);
      namespace = existing.id.split(".")[0];
    }
    // Recover if a previous install created the capability but stopped before the view.
    const presentationArgs = ["capabilities:presentation", existing.id, "--capability-version", "1"];
    try {
      execFileSync("smartthings", [...presentationArgs, "--json"], { stdio: "pipe" });
    } catch (error) {
      if (!/status (403|404)\b/.test(String(error.stderr))) throw error;
      fs.writeFileSync(viewFile, JSON.stringify({ id: existing.id, version: 1, ...view }));
      cli(["capabilities:presentation:create", existing.id, "--capability-version", "1", "-i", viewFile]);
    }
  }
  return namespace;
}

function channelForHub(hub, channel, directory) {
  if (!channel) {
    let target = cli(["edge:channels"]).find(item => item.name === channelName);
    if (!target) {
      const request = path.join(directory, "channel.json");
      fs.writeFileSync(request, JSON.stringify({
        name: channelName, description: "Linux PC Control Edge driver",
      }));
      target = cli(["edge:channels:create", "-i", request]);
    }
    channel = target.channelId;
  }
  const enrolled = cli(["edge:channels:enrollments", hub]);
  if (!enrolled.some(item => item.channelId === channel)) {
    execFileSync("smartthings", ["edge:channels:enroll", hub, "-C", channel], { stdio: "inherit" });
  }
  return channel;
}

function edit(directory, filename, anchor, replacement) {
  const target = path.join(directory, filename);
  const source = fs.readFileSync(target, "utf8");
  if (source.indexOf(anchor) < 0 || source.indexOf(anchor) !== source.lastIndexOf(anchor)) {
    throw new Error("Cannot apply Linux driver changes to " + filename);
  }
  fs.writeFileSync(target, source.replace(anchor, () => replacement));
}

function build(namespace, output) {
  if (!/^[a-z0-9]{8,20}$/.test(namespace)) throw new Error("Invalid SmartThings namespace");
  execFileSync(process.execPath, [path.join(edge, "tools/build.js"), "--out", output, "--quiet"]);
  edit(output, "config.yml", "name: SmartThings PC Control\npackageKey: smartthings-pc-control-driver",
    "name: SmartThings PC Control for Linux\npackageKey: smartthings-pc-control-linux-driver");
  edit(output, "config.yml", "Control and monitor a Windows PC", "Control and monitor a Linux PC");
  const capabilities = [...metrics.map(([name]) => name), modeName]
    .map(name => "      - id: " + namespace + "." + name.toLowerCase() + "\n        version: 1").join("\n");
  for (const filename of fs.readdirSync(path.join(output, "profiles"))) {
    const profile = path.join("profiles", filename);
    const header = "  - id: main\n    capabilities:\n      - id: switch\n        version: 1\n";
    edit(output, profile, header, header + capabilities + "\n");
  }
  const module = fs.readFileSync(path.join(__dirname, "monitoring.lua"), "utf8");
  fs.writeFileSync(path.join(output, "src/linux_monitoring.lua"), module.replace("__LINUX_NAMESPACE__", namespace));

  const monitoring = 'local monitoring = require "linux_monitoring"\n';
  const statusFile = path.join(output, "src/model/status.lua");
  fs.renameSync(statusFile, path.join(output, "src/model/status_base.lua"));
  fs.writeFileSync(statusFile, monitoring + `
local status = require "model.status_base"
local initial = status.initial_rows
local apply = status.apply_status
local attributes = status.attributes_used
function status.initial_rows(lang, version, last_status, watch)
  return monitoring.append_status(initial(lang, version, last_status, watch), last_status)
end
function status.apply_status(device_state, body, opts)
  return monitoring.append_status(apply(device_state, body, opts), body)
end
function status.attributes_used()
  return monitoring.attributes_used(attributes())
end
return status
`);
  const rowsFile = path.join(output, "src/device/rows.lua");
  fs.renameSync(rowsFile, path.join(output, "src/device/rows_base.lua"));
  fs.writeFileSync(rowsFile, monitoring + `
local rows = require "device.rows_base"
local fields = require "device.fields"
local offline_rows = rows.offline_rows
function rows.offline_rows(device, state)
  local records = offline_rows(device, state)
  local last_status = (fields.extras(device) or {}).last_status
  if #records > 0 and last_status and last_status.platform == "linux" then
    monitoring.append_readings(records)
  end
  return records
end
return rows
`);
  const start = "local pc_driver = Driver(";
  edit(output, "src/init.lua", start, monitoring +
    "capability_handlers[monitoring.MODE_CAPABILITY] = monitoring.handlers(capabilities)\n\n" + start);
}

const [first, second, third] = process.argv.slice(2);
if (first === "--build-only" && second && third) {
  build(second, path.resolve(third));
} else if (first && first !== "--build-only") {
  if (!uuid.test(first) || (second && !uuid.test(second))) {
    throw new Error("Supply a SmartThings hub UUID and, optionally, a channel UUID");
  }
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "pc-control-linux-"));
  try {
    const namespaces = third ? [] : cli(["capabilities:namespaces"]);
    if (namespaces.length > 1) throw new Error("Supply your capability namespace as the third argument");
    const namespace = register(third || namespaces[0]?.name, directory);
    const output = path.join(directory, "driver");
    build(namespace, output);
    const channel = channelForHub(first, second, directory);
    execFileSync("smartthings", ["edge:drivers:package", output, "--hub", first, "--channel", channel],
      { stdio: "inherit" });
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
} else {
  console.error("Usage: node linux/smartthings/install-driver.js HUB_ID [CHANNEL_ID [NAMESPACE]]");
  process.exitCode = 2;
}
