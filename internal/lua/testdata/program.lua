-- Queue, class and closure exercises whose output has to match the real Lua.
local Queue = {}
Queue.__index = Queue
function Queue.new() return setmetatable({ first = 1, last = 0, items = {} }, Queue) end
function Queue:push(v) self.last = self.last + 1; self.items[self.last] = v end
function Queue:pop()
  if self.first > self.last then return nil end
  local v = self.items[self.first]
  self.items[self.first] = nil
  self.first = self.first + 1
  return v
end
local q, sum = Queue.new(), 0
for i = 1, 1000 do
  q:push(i)
  if i % 3 == 0 then sum = sum + q:pop() end
end
while true do
  local v = q:pop()
  if not v then break end
  sum = sum + v
end
print("queue", sum)

-- a small JSON writer with sorted keys
local function encode(v, out)
  local t = type(v)
  if t == "table" then
    if #v > 0 then
      out[#out + 1] = "["
      for i, x in ipairs(v) do
        if i > 1 then out[#out + 1] = "," end
        encode(x, out)
      end
      out[#out + 1] = "]"
    else
      local keys = {}
      for k in pairs(v) do keys[#keys + 1] = k end
      table.sort(keys)
      out[#out + 1] = "{"
      for i, k in ipairs(keys) do
        if i > 1 then out[#out + 1] = "," end
        out[#out + 1] = ("%q:"):format(k)
        encode(v[k], out)
      end
      out[#out + 1] = "}"
    end
  elseif t == "string" then
    out[#out + 1] = '"' .. v:gsub('[%c"\\]', function(c) return ("\\u%04x"):format(c:byte()) end) .. '"'
  else
    out[#out + 1] = tostring(v)
  end
  return out
end
print(table.concat(encode({ name = "x\ny", list = { 1, 2.5, "a", { z = true } }, empty = {} }, {})))

-- tokenizer and a recursive calculator
local function calc(src)
  local toks, pos = {}, 1
  for num, op in src:gmatch("%s*(%d*%.?%d*)([-+*/()]?)") do
    if num ~= "" then toks[#toks + 1] = tonumber(num) end
    if op ~= "" then toks[#toks + 1] = op end
  end
  local expr
  local function atom()
    local t = toks[pos]
    pos = pos + 1
    if t == "(" then
      local v = expr()
      assert(toks[pos] == ")", "missing )")
      pos = pos + 1
      return v
    elseif t == "-" then
      return -atom()
    end
    return t
  end
  local function term()
    local v = atom()
    while toks[pos] == "*" or toks[pos] == "/" do
      local op = toks[pos]
      pos = pos + 1
      if op == "*" then v = v * atom() else v = v / atom() end
    end
    return v
  end
  function expr()
    local v = term()
    while toks[pos] == "+" or toks[pos] == "-" do
      local op = toks[pos]
      pos = pos + 1
      v = op == "+" and v + term() or v - term()
    end
    return v
  end
  return expr()
end
print(calc("1 + 2 * (3 - 4) / 8"), calc("-(2+3)*4"), calc("10/4"), pcall(calc, "(1+2"))

-- sieve, sort with ties, string building
local sieve, primes = {}, {}
for i = 2, 200 do
  if not sieve[i] then
    primes[#primes + 1] = i
    for j = i * i, 200, i do sieve[j] = true end
  end
end
print(#primes, table.concat(primes, " "))
math.randomseed(7)
local people = {}
for i = 1, 60 do people[i] = { id = i, age = math.random(1, 9) } end
table.sort(people, function(a, b) return a.age < b.age end)
for i = 1, 60 do people[i] = people[i].id .. ":" .. people[i].age end
print(table.concat(people, " "))

-- errors, handlers and closing in order
local function res(name) return setmetatable({}, { __close = function(_, e) print("close", name, e) end }) end
print(pcall(function()
  local a <close> = res "a"
  for i = 1, 3 do
    local b <close> = res("b" .. i)
    if i == 2 then error({ code = i }) end
  end
end) == false)
print(select("#", pcall(function()
  local a <close> = res "c"
  return 1, nil, nil
end)))
local function each(n)
  local i = 0
  return function() i = i + 1; if i <= n then return i end end, nil, nil, res "iterator"
end
for i in each(5) do if i == 3 then break end end
print((function() for i in each(5) do if i == 2 then return "early" end end end)())
print(xpcall(function() local t; t.x = 1 end, function(m) return "handled: " .. m end))

-- tail calls don't use up the stack
local function loop(n, acc) if n == 0 then return acc end return loop(n - 1, acc + n) end
print(loop(100000, 0))
local function even(n) if n == 0 then return true end return (function(m) if m == 0 then return false end return even(m - 1) end)(n - 1) end
print(even(10000), even(10001))

-- memoized fibonacci through __index
local fib = setmetatable({ 1, 1 }, { __index = function(t, n) local v = t[n - 1] + t[n - 2]; t[n] = v; return v end })
print(fib[60], fib[90], #fib)
