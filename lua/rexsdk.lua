-- rex-sdk-go support module, written by `rexsdk install`. Do not edit.
-- Load it from init.lua, and add a line for each Go program with actions:
--
--   local rexsdk = require("rexsdk")
--   rexsdk.app("~/go/bin/myapp")
--
-- It defines rexsdk_prompt, which shows rex.ui prompts for Go programs, and
-- the actions of the programs passed to rexsdk.app.

local M = {}

-- The rex CLI that `rexsdk install` found, for programs that don't find rex
-- in the server's PATH.
local rex_cli = ""

rex.action{
  name        = "rexsdk_prompt",
  title       = "rex-sdk-go: Prompt",
  description = "Shows a prompt for a Go program. Used by rex-sdk-go.",
  category    = "rex-sdk-go",
  args        = { kind = "string", spec = "object" },
  run         = function(ctx, args)
    local ask = rex.ui.pick
    if args.kind == "input" then ask = rex.ui.input end
    local value, reason, detail = ask(args.spec)
    if value == nil then return { reason = reason, detail = detail } end
    return { value = value }
  end,
}

-- The address of this server, so the program talks to it and not to the
-- default one. rex-sdk-go reads it from REXSDK_SERVER.
local function server_address()
  local st = rex.call("server.status", {})
  for _, l in ipairs((st or {}).listeners or {}) do
    if l.transport == "unix" then return l.endpoint end
  end
end

-- Shown by `rex config check` and in the server's log.
local function warn(msg)
  pcall(function() io.stderr:write("rexsdk: " .. msg .. "\n") end)
end

local function argv_of(command)
  local argv = {}
  if type(command) == "string" then
    argv[1] = command
  elseif type(command) == "table" then
    for i, v in ipairs(command) do argv[i] = tostring(v) end
  end
  if argv[1] and argv[1]:sub(1, 2) == "~/" then
    local home = os.getenv("HOME") or os.getenv("USERPROFILE")
    if home then argv[1] = home .. argv[1]:sub(2) end
  end
  return argv
end

-- Asks the program for its actions. It writes them as a Lua module and prints
-- the module's path, which is required, not read: Rex's configuration hash
-- covers required modules, and Rex apps fetch the keymap again only when the
-- hash changes. So a program whose actions change updates them on reload.
local loads = 0
local function describe(argv)
  local r, err = rex.exec(argv, { env = { REXSDK_DESCRIBE = "1" }, timeout = 5 })
  if r == nil then return nil, tostring(err) end -- names the program
  if not r.ok then
    local msg = (r.stderr or ""):gsub("%s+$", "")
    if msg == "" then msg = "exited with status " .. tostring(r.code) end
    return nil, argv[1] .. ": " .. msg
  end
  local path
  for p in (r.stdout or ""):gmatch("rexsdk%-module: ([^\r\n]+)") do path = p end
  if path == nil then
    return nil, argv[1] .. ": it listed no actions; does main call HandleAction first?"
  end
  loads = loads + 1
  local saved = package.path
  package.path = path -- a template without "?" names this one file
  local ok, app = pcall(require, "rexsdk_app_" .. loads)
  package.path = saved
  if not ok then return nil, tostring(app) end
  if type(app) ~= "table" then return nil, path .. ": no actions" end
  return app
end

-- app adds a Go program's actions to Rex: command is the program's path, or
-- a table of its path and arguments. Each action runs the program with the
-- request in REXSDK_ACTION and waits for it. Only REXSDK_ variables are set;
-- Rex's own REX_ ones are left alone. The server keeps handling other actions
-- meanwhile, including the program's own prompts. A failure shows the
-- program's stderr. It returns true when the actions were added.
function M.app(command)
  local argv = argv_of(command)
  if argv[1] == nil then
    warn("rexsdk.app needs a program path")
    return false
  end
  local app, err = describe(argv)
  if app == nil then
    warn(err)
    return false
  end
  for _, a in ipairs(app.actions or {}) do
    rex.action{
      name        = a.name,
      title       = a.title,
      description = a.description,
      category    = a.category,
      run         = function(ctx, args)
        local r, err = rex.exec(argv, { env = {
          REXSDK_ACTION = rex.json.encode({ action = a.name, args = args, ctx = ctx }),
          REXSDK_SERVER = server_address() or false,
          REXSDK_REX    = rex_cli ~= "" and rex_cli or false,
        } })
        if r == nil then error(app.name .. ": " .. tostring(err), 0) end
        if not r.ok then
          local msg = (r.stderr or ""):gsub("%s+$", "")
          if msg == "" then msg = "exited with status " .. tostring(r.code) end
          error(app.name .. ": " .. msg, 0)
        end
      end,
    }
    -- Never take a key that init.lua binds above this line.
    if a.key and #rex.bindings{ key = a.key } == 0 then
      rex.bind(a.key, a.name)
    end
  end
  return true
end

return M
