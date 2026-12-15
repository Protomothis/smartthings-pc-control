-- #194: the load card's trend rows - the last few minutes of one reading as a
-- sparkline ("▂▃▅▇▆▃▂▁▁▂▃▅"). Pure: a buffer is a plain table the caller keeps
-- (device/rows.lua, in memory only), and every function takes the time.
--
-- The app has no gauge, bar or chart for a custom capability (platform notes
-- "상세 화면(detailView) 위젯"), so the picture is text. One bucket per
-- `width` seconds, oldest on the left; a bucket is the AVERAGE of the samples
-- that fell into it. Not the max: the samples are snapshots taken at the poll
-- interval (10 s to 5 min), and the max of six snapshots (10 s) sits higher
-- than the max of two (30 s) for the same load - the picture would change with
-- a preference. The average does not, and a burst still lifts its bucket.
-- A bucket without a sample (the PC away, a reading the client cannot take,
-- the minutes before this run) is a gap.

local trend = {}

-- How many buckets a row shows: twelve minutes at the default width.
trend.BUCKETS = 12
-- Lowest to highest. U+2581..U+2588, three bytes each in UTF-8.
trend.LEVELS = { "▁", "▂", "▃", "▄", "▅", "▆", "▇", "█" }
-- A bucket without a sample. Not a space: the app may trim it, and a blank
-- next to "▁" (zero) would read as "nothing" either way.
trend.GAP = "·"

--- An empty buffer.
function trend.new()
  return { index = nil, buckets = {} }
end

-- The bucket number of epoch second `now`.
local function bucket_of(now, width)
  return math.floor((tonumber(now) or 0) / width)
end

--- Move `buf` on to the bucket of `now`: the buckets that passed without a
--- sample become gaps, the oldest fall off. A clock that went back (an NTP
--- step) starts over rather than painting the future.
function trend.advance(buf, now, width)
  local index = bucket_of(now, width)
  if buf.index == nil or index < buf.index or index - buf.index >= trend.BUCKETS then
    buf.index = index
    buf.buckets = {}
    return buf
  end
  local shift = index - buf.index
  if shift > 0 then
    local moved = {}
    for i = 1 + shift, trend.BUCKETS do
      moved[i - shift] = buf.buckets[i]
    end
    buf.buckets = moved
    buf.index = index
  end
  return buf
end

--- Add one sample (a number, or nil for "no reading") at `now`. The buckets
--- are `[1]` oldest .. `[BUCKETS]` the one `now` falls in.
function trend.add(buf, now, width, value)
  trend.advance(buf, now, width)
  if type(value) == "number" and value == value and value ~= math.huge and value >= 0 then
    local b = buf.buckets[trend.BUCKETS] or { sum = 0, n = 0 }
    b.sum = b.sum + value
    b.n = b.n + 1
    buf.buckets[trend.BUCKETS] = b
  end
  return buf
end

--- The bucket averages, oldest first: a list of `BUCKETS` numbers or false
--- (a gap; not nil, so the list has a length).
function trend.averages(buf)
  local out = {}
  for i = 1, trend.BUCKETS do
    local b = (buf or {}).buckets and buf.buckets[i]
    out[i] = (b and b.n > 0) and (b.sum / b.n) or false
  end
  return out
end

--- The largest average, or nil when every bucket is a gap.
function trend.peak(averages)
  local peak
  for _, v in ipairs(averages) do
    if v and (peak == nil or v > peak) then
      peak = v
    end
  end
  return peak
end

--- The level character of `value` on a 0..`scale` axis: the eight levels
--- split it evenly, the top one includes `scale` itself, beyond it is capped.
function trend.level(value, scale)
  if not scale or scale <= 0 then
    return trend.LEVELS[1]
  end
  local i = math.floor(value / scale * #trend.LEVELS) + 1
  if i < 1 then
    i = 1
  elseif i > #trend.LEVELS then
    i = #trend.LEVELS
  end
  return trend.LEVELS[i]
end

--- The sparkline of `averages` (from `trend.averages`) on 0..`scale`.
function trend.spark(averages, scale)
  local out = {}
  for i, v in ipairs(averages) do
    out[i] = v and trend.level(v, scale) or trend.GAP
  end
  return table.concat(out)
end

return trend
