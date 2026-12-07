-- rex-sdk-go support module, written by `rexsdk install`. Do not edit.
-- Load it from init.lua with:  require("rexsdk")
--
-- It defines rexsdk_prompt, which shows rex.ui prompts for Go programs, and
-- the actions that Go programs install in rexsdk_apps/*.lua. Those are loaded
-- with require, so that apps see the keymap change when they change.

local here = (debug.getinfo(1, "S").source:gsub("^@", "")):match("^(.*[/\\])") or "./"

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

-- Each action runs the Go program with the request in REXSDK_ACTION and waits
-- for it. Only REXSDK_ variables are set; Rex's own REX_ ones are left alone. The server keeps handling other actions meanwhile, including the
-- program's own prompts. A failure shows the program's stderr.
local function define(app)
  for _, a in ipairs(app.actions or {}) do
    rex.action{
      name        = a.name,
      title       = a.title,
      description = a.description,
      category    = a.category,
      run         = function(ctx, args)
        local r, err = rex.exec(app.command, { env = {
          REXSDK_ACTION = rex.json.encode({ action = a.name, args = args, ctx = ctx }),
          REXSDK_SERVER = server_address() or false,
          REXSDK_REX    = app.rex or false,
        } })
        if r == nil then error(app.name .. ": " .. tostring(err), 0) end
        if not r.ok then
          local msg = (r.stderr or ""):gsub("%s+$", "")
          if msg == "" then msg = "exited with status " .. tostring(r.code) end
          error(app.name .. ": " .. msg, 0)
        end
      end,
    }
    -- Never take a key that init.lua already binds.
    if a.key and #rex.bindings{ key = a.key } == 0 then
      rex.bind(a.key, a.name)
    end
  end
end

local ls = rex.exec({ "ls", here .. "rexsdk_apps" })
if ls ~= nil and ls.ok then
  for file in ls.stdout:gmatch("[^\n]+") do
    local name = file:match("^([%w_-]+)%.lua$")
    if name then
      local ok, app = pcall(require, "rexsdk_apps." .. name)
      if ok and type(app) == "table" then define(app) end
    end
  end
end
