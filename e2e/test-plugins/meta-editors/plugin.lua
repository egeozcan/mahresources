-- Meta Editors plugin for mahresources
-- Provides 17 shortcodes for inline editing of entity meta JSON fields.
-- Usage in templates: [plugin:meta-editors:shortcode-name path="meta.field" ...]
-- Each shortcode renders an Alpine.js component that saves via the editMeta API.

plugin = {
    api_version = 1,
    capabilities = { "inject", "render" },
    name = "meta-editors",
    version = "1.0",
    description = "17 interactive shortcodes and 4 automatic metadata editors for entity forms.",
}

-- ---------------------------------------------------------------------------
-- Helpers
-- ---------------------------------------------------------------------------

--- Escape a value for output: HTML metacharacters, and the shortcode brackets
--- with them, because this plugin's output goes back through the shortcode
--- processor and a value somebody typed into a meta field would otherwise run
--- there as a shortcode. See mah.html_escape in plugin_system/manager.go.
local function html_escape(str)
    if str == nil then return "" end
    str = tostring(str)
    str = str:gsub("&", "&amp;")
    str = str:gsub("<", "&lt;")
    str = str:gsub(">", "&gt;")
    str = str:gsub('"', "&quot;")
    str = str:gsub("'", "&#39;")
    str = str:gsub("%[", "&#91;")
    str = str:gsub("%]", "&#93;")
    return str
end

--- Navigate a dot-separated path inside a table.
local function get_nested(tbl, path)
    if type(tbl) ~= "table" or not path or path == "" then return nil end
    local current = tbl
    for segment in path:gmatch("[^%.]+") do
        if type(current) ~= "table" then return nil end
        current = current[segment]
    end
    return current
end

--- Convert a Lua value to a JSON string safe for embedding in HTML attributes.
local function json_value(val)
    if val == nil then return "null" end
    local t = type(val)
    if t == "boolean" then return val and "true" or "false" end
    if t == "number" then return tostring(val) end
    if t == "string" then return mah.json.encode(val) end
    if t == "table" then return mah.json.encode(val) end
    return "null"
end

--- Longest numeric attribute text considered at all. The longest legal value is
--- a signed 54-digit binary literal with a separator between every digit pair
--- (1 + 2 + 54 + 53 = 110 bytes), under this.
local NUM_ATTR_MAX_LEN = 128

--- Trim ECMAScript WhiteSpace and LineTerminator from both edges in linear
--- time, on UTF-8 bytes (the shortcode parser decodes &nbsp; to U+00A0, which
--- the old Alpine expression accepted). A backtracking pattern such as
--- "^%s*(.-)%s*$" is quadratic on a long run of spaces, and a pattern runs
--- inside a native function the Lua deadline cannot interrupt.
--- Returns the byte length of the whitespace character starting at i, or 0.
local function space_len_at(str, i)
    local b = str:byte(i)
    if b == 32 or (b >= 9 and b <= 13) then return 1 end
    if b == 0xC2 then return str:byte(i + 1) == 0xA0 and 2 or 0 end -- U+00A0
    if b == 0xE1 then return (str:byte(i + 1) == 0x9A and str:byte(i + 2) == 0x80) and 3 or 0 end -- U+1680
    if b == 0xE2 then
        local b2, b3 = str:byte(i + 1), str:byte(i + 2)
        if b2 == 0x80 and b3 and ((b3 >= 0x80 and b3 <= 0x8A) or b3 == 0xA8 or b3 == 0xA9 or b3 == 0xAF) then
            return 3 -- U+2000-200A, U+2028, U+2029, U+202F
        end
        if b2 == 0x81 and b3 == 0x9F then return 3 end -- U+205F
        return 0
    end
    if b == 0xE3 then return (str:byte(i + 1) == 0x80 and str:byte(i + 2) == 0x80) and 3 or 0 end -- U+3000
    if b == 0xEF then return (str:byte(i + 1) == 0xBB and str:byte(i + 2) == 0xBF) and 3 or 0 end -- U+FEFF
    return 0
end

--- Length of the whitespace character ending at byte i, or 0.
local function space_len_ending_at(str, i)
    for n = 1, 3 do
        local start = i - n + 1
        if start >= 1 and space_len_at(str, start) == n then return n end
    end
    return 0
end

local function trim_linear(str)
    local first = 1
    local n = #str
    while first <= n do
        local l = space_len_at(str, first)
        if l == 0 then break end
        first = first + l
    end
    if first > n then return "" end
    local last = n
    while last > first do
        local l = space_len_ending_at(str, last)
        if l == 0 then break end
        last = last - l
    end
    return str:sub(first, last)
end

--- A run of digits (already known to hold only digits of the radix and '_')
--- with JavaScript numeric separators: each '_' sits between two digits, so the
--- run neither starts nor ends with one and has no doubled one. Returns the
--- digits with the separators removed, or nil when the run is malformed.
local function strip_separators(run)
    if run == "" or run:sub(1, 1) == "_" or run:sub(-1) == "_" or run:find("__", 1, true) then
        return nil
    end
    return (run:gsub("_", ""))
end

--- A numeric shortcode attribute as a finite number, or the default when it is
--- not one. The result goes into Alpine expressions as JavaScript source, so the
--- attribute text itself never may: html_escape cannot help where no quote has
--- to be broken out of (issue #169). Only a plain decimal is a number here:
--- optional sign, digits with an optional fraction, optional exponent
--- ("1e-2", "2.5E3", ".5"), or a hexadecimal integer literal (optional sign,
--- 0x or 0X, hex digits only: "0x10" is 16, "-0x2" is -2); the converted
--- number is emitted, never the source text. Binary and octal integer literals
--- (0b/0B with [01]+, 0o/0O with [0-7]+, same optional sign) are numbers too,
--- as in JavaScript. Sloppy-mode legacy literals follow JavaScript too (Alpine
--- evaluates with new Function): an optional sign, "0" and one or more digits
--- all in 0-7 is legacy octal ("010" is 8, "012" is 10, "-07" is -7, "00" is 0,
--- exact to 2^53 like 0o); a zero-prefixed integer with an 8 or 9 is legacy
--- decimal ("08" is 8, "019" is 19, "08.5" is 8.5). A fraction or exponent after
--- a legacy-octal-looking prefix ("010.5", "010e1", "010.") is a SyntaxError in
--- JavaScript and takes the default.
--- Numeric separators follow the JavaScript rules: one '_' between two digits
--- of the literal's radix, in the integer part, the fraction or the exponent
--- digits, and after the 0x/0b/0o prefix only between digits ("1_000" is 1000,
--- "0x1_0" is 16, "1e1_0" is 1e10). A separator that is leading, trailing,
--- doubled, next to '.', 'e', a sign or a prefix, or in a leading-zero decimal
--- ("0_1", "01_0"), takes the default. Separators are removed before conversion.
--- Every radix form is exact up to 2^53 after leading zeroes are stripped,
--- checked on the digit text. "inf", "nan" and anything else take the default.
--- Text longer than NUM_ATTR_MAX_LEN bytes takes the default before any pattern
--- runs. The mantissa is normalised to carry a '.', because GopherLua's
--- tonumber rejects "1e-2" but accepts "1.0e-2".
local function num_attr(str, default)
    if type(str) ~= "string" or #str > NUM_ATTR_MAX_LEN then return default end
    local s = trim_linear(str)
    local sign, rest = s:match("^([+-]?)(.+)$")
    if not rest then return default end
    local hex = rest:match("^0[xX]([%x_]+)$")
    if hex then
        hex = strip_separators(hex)
        if not hex then return default end
        hex = hex:gsub("^0+", "") -- leading zeroes carry no magnitude
        -- Exact integers reach 2^53 (0x20000000000000, 14 digits). Longer
        -- strings are rejected before conversion so tonumber never sees a
        -- value that could wrap or round; at 14 digits the digit text is
        -- compared (a float would round 2^53+1 down to 2^53 and pass).
        if #hex > 14 then return default end
        if #hex == 14 and hex:lower() > "20000000000000" then return default end
        local h = hex == "" and 0 or tonumber(hex, 16)
        if h == nil then return default end
        if sign == "-" then h = -h end
        return h
    end
    local radix_forms = {
        {"^0[bB]([01_]+)$", 2, 54, "100000000000000000000000000000000000000000000000000000"},
        {"^0[oO]([0-7_]+)$", 8, 18, "400000000000000000"},
    }
    for _, f in ipairs(radix_forms) do
        local digits = rest:match(f[1])
        if digits then
            digits = strip_separators(digits)
            if not digits then return default end
            digits = digits:gsub("^0+", "")
            if #digits > f[3] then return default end
            if #digits == f[3] and digits > f[4] then return default end
            local r = digits == "" and 0 or tonumber(digits, f[2])
            if r == nil then return default end
            if sign == "-" then r = -r end
            return r
        end
    end
    local legacy = rest:match("^0([0-7]+)$")
    if legacy then
        legacy = legacy:gsub("^0+", "")
        if #legacy > 18 then return default end
        if #legacy == 18 and legacy > "400000000000000000" then return default end
        local o = legacy == "" and 0 or tonumber(legacy, 8)
        if o == nil then return default end
        if sign == "-" then o = -o end
        return o
    end
    -- Legacy octal digits followed by a fraction or exponent do not parse.
    if rest:find("^0[0-7]+[%.eE]") then return default end
    local mant, exp = rest:match("^([%d_%.]+)[eE]([+-]?[%d_]+)$")
    if not mant then mant = rest:match("^([%d_%.]+)$") end
    if not mant then return default end
    local ip, dot, fp = mant:match("^([%d_]*)(%.?)([%d_]*)$")
    if not ip or (ip == "" and fp == "") then return default end
    if ip ~= "" then
        -- "0_1" and "01_0" are legacy-octal-like and invalid in JavaScript.
        if ip:find("_", 1, true) and #ip > 1 and ip:sub(1, 1) == "0" then return default end
        ip = strip_separators(ip)
        if not ip then return default end
    end
    if fp ~= "" then
        fp = strip_separators(fp)
        if not fp then return default end
    end
    mant = (ip == "" and "0" or ip) .. "." .. (fp == "" and "0" or fp)
    if exp then
        local esign, edigits = exp:match("^([+-]?)(.+)$")
        edigits = strip_separators(edigits)
        if not edigits then return default end
        exp = esign .. edigits
    end
    local n = tonumber(exp and (mant .. "e" .. exp) or mant)
    if n == nil or n ~= n or n == math.huge or n == -math.huge then return default end
    if sign == "-" then n = -n end
    return n
end

--- Generate a short random ID for unique element references.
local function make_id()
    local chars = "abcdefghijklmnopqrstuvwxyz0123456789"
    local parts = {}
    for _ = 1, 8 do
        local i = math.random(1, #chars)
        parts[#parts + 1] = chars:sub(i, i)
    end
    return "me_" .. table.concat(parts)
end

--- Parse a comma-separated string into an ordered array of trimmed strings.
local function parse_csv(str)
    local arr = {}
    if not str or str == "" then return arr end
    for item in str:gmatch("[^,]+") do
        arr[#arr + 1] = item:match("^%s*(.-)%s*$")
    end
    return arr
end

--- Build the JavaScript save function string for a meta-editor's x-data.
--- In preview mode, returns a visual-only no-op that updates state without API calls.
local function build_save_fn(ctx)
    if ctx.preview then
        return 'save(v) { this.val = v; this.saved = true; setTimeout(() => this.saved = false, 1500); }'
    end
    return string.format(
        'async save(v) { '
        .. 'this.saving = true; '
        .. 'try { await window.__metaEditorsSave(%s, %d, %s, v); this.val = v; this.saved = true; setTimeout(() => this.saved = false, 1500); } '
        .. 'catch(e) { console.error(e); } '
        .. 'this.saving = false; }',
        -- JS string literals; the caller HTML-escapes the whole x-data once.
        json_value(ctx.entity_type), ctx.entity_id, json_value(ctx.attrs.path)
    )
end

--- Build the x-data JSON object for a shortcode.
--- Returns the string to place inside x-data="...".
local function build_xdata(ctx, initial_value)
    return string.format(
        '{ val: %s, saving: false, saved: false, %s }',
        json_value(initial_value), build_save_fn(ctx)
    )
end

--- Build save status indicator spans.
local function save_indicators()
    return '<span x-show="saving" class="text-xs text-stone-400 ml-1">Saving...</span>'
        .. '<span x-show="saved" x-transition class="text-xs text-green-600 ml-1">&#10003;</span>'
end

--- Return an error message if the path attribute is missing.
local function require_path(name, ctx)
    if not ctx.attrs or not ctx.attrs.path or ctx.attrs.path == "" then
        return string.format(
            '<p class="text-sm text-red-500">[%s]: &quot;path&quot; attribute is required</p>',
            html_escape(name)
        )
    end
    return nil
end

-- ---------------------------------------------------------------------------
-- Page-bottom injection: save helper script
-- ---------------------------------------------------------------------------

local function render_save_helper(ctx)
    return [[<script>
if (!window.__metaEditorsSave) {
  window.__metaEditorsSave = async function(entityType, entityId, path, value) {
    const form = new URLSearchParams();
    form.set('path', path);
    form.set('value', JSON.stringify(value));
    const resp = await fetch('/v1/' + entityType + '/editMeta?id=' + entityId, {
      method: 'POST', body: form,
      headers: {'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json'}
    });
    if (!resp.ok) throw new Error(await resp.text());
    return resp.json();
  };
}
</script>]]
end

-- ---------------------------------------------------------------------------
-- 1. slider
-- ---------------------------------------------------------------------------

local function render_slider(ctx)
    local err = require_path("slider", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = 0 end
    local min = num_attr(ctx.attrs.min, 0)
    local max = num_attr(ctx.attrs.max, 100)
    local step = num_attr(ctx.attrs.step, 1)
    local label = ctx.attrs.label

    local xdata = build_xdata(ctx, tonumber(val) or 0)
    local title_text = string.format("Edit: %s (range %s-%s)", ctx.attrs.path, min, max)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="flex items-center gap-2 text-sm py-1.5 max-w-full">', html_escape(title_text), html_escape(xdata))
    if label then
        parts[#parts + 1] = string.format('<span class="text-stone-600 shrink-0">%s</span>', html_escape(label))
    end
    parts[#parts + 1] = '<span x-text="val" class="font-mono font-bold w-8 text-right shrink-0"></span>'
    parts[#parts + 1] = string.format(
        '<input type="range" :min="%s" :max="%s" :step="%s" x-model.number="val" @change="save(val)" class="flex-1 min-w-0 accent-amber-700">',
        json_value(min), json_value(max), json_value(step)
    )
    parts[#parts + 1] = string.format('<span class="text-stone-400 text-xs">/ %s</span>', json_value(max))
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 2. stepper
-- ---------------------------------------------------------------------------

local function render_stepper(ctx)
    local err = require_path("stepper", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = 0 end
    local min = num_attr(ctx.attrs.min, 0)
    local max = num_attr(ctx.attrs.max, 100)
    local step = num_attr(ctx.attrs.step, 1)

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, min: %s, max: %s, step: %s, %s }',
        json_value(tonumber(val) or 0),
        json_value(min), json_value(max), json_value(step),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (range %s-%s)", ctx.attrs.path, min, max)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="inline-flex items-center gap-1 text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<button @click="val = Math.max(min, val - step); save(val)" :disabled="val <= min" '
        .. 'class="w-7 h-7 rounded border border-stone-300 text-stone-600 hover:bg-stone-100 disabled:opacity-30">'
        .. '&#8722;</button>'
    parts[#parts + 1] = '<span x-text="val" class="font-mono font-bold w-10 text-center"></span>'
    parts[#parts + 1] = '<button @click="val = Math.min(max, val + step); save(val)" :disabled="val >= max" '
        .. 'class="w-7 h-7 rounded border border-stone-300 text-stone-600 hover:bg-stone-100 disabled:opacity-30">'
        .. '+</button>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 3. star-rating
-- ---------------------------------------------------------------------------

local function render_star_rating(ctx)
    local err = require_path("star-rating", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = 0 end
    local max = num_attr(ctx.attrs.max, 5)

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, hover: 0, max: %s, %s }',
        json_value(tonumber(val) or 0), json_value(max),
        build_save_fn(ctx)
    )

    local star_svg = '<svg class="w-5 h-5" viewBox="0 0 20 20" '
        .. ':fill="i <= (hover || val) ? \'#f59e0b\' : \'none\'" '
        .. ':stroke="i <= (hover || val) ? \'#f59e0b\' : \'#d6d3d1\'" stroke-width="1.5">'
        .. '<path d="M10 1l2.39 4.84L17.3 6.7l-3.65 3.56.86 5.02L10 13.07l-4.51 2.21.86-5.02L2.7 6.7l4.91-.86L10 1z"/>'
        .. '</svg>'

    local title_text = string.format("Edit: %s (1-%s stars)", ctx.attrs.path, max)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="inline-flex items-center gap-0.5 py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<template x-for="i in max" :key="i">'
    parts[#parts + 1] = '<button @click="save(i === val ? 0 : i)" @mouseenter="hover = i" @mouseleave="hover = 0" '
        .. 'class="p-0 focus:outline-hidden" :aria-label="\'Rate \' + i + \' of \' + max">'
    parts[#parts + 1] = star_svg
    parts[#parts + 1] = '</button>'
    parts[#parts + 1] = '</template>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 4. toggle
-- ---------------------------------------------------------------------------

local function render_toggle(ctx)
    local err = require_path("toggle", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = false end
    local label = ctx.attrs.label

    local xdata = build_xdata(ctx, val)

    local title_text = string.format("Edit: %s (toggle)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="inline-flex items-center gap-2 text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    if label then
        parts[#parts + 1] = string.format('<span class="text-stone-600">%s</span>', html_escape(label))
    end
    parts[#parts + 1] = '<button @click="save(!val)" role="switch" :aria-checked="val" '
        .. ':class="val ? \'bg-amber-600\' : \'bg-stone-300\'" '
        .. 'class="relative inline-flex h-6 w-11 items-center rounded-full transition-colors focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:ring-offset-1">'
        .. '<span :class="val ? \'translate-x-6\' : \'translate-x-1\'" '
        .. 'class="inline-block h-4 w-4 rounded-full bg-white transition-transform shadow"></span>'
        .. '</button>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 5. multi-select
-- ---------------------------------------------------------------------------

local function render_multi_select(ctx)
    local err = require_path("multi-select", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = {} end
    local options = parse_csv(ctx.attrs.options or "")
    local labels = parse_csv(ctx.attrs.labels or "")

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, options: %s, labels: %s, '
        .. 'toggle(opt) { let a = [...this.val]; let i = a.indexOf(opt); if(i>=0) a.splice(i,1); else a.push(opt); this.save(a); }, '
        .. '%s }',
        json_value(val), json_value(options), json_value(labels),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (multi-select)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="flex flex-wrap gap-1 py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<template x-for="(opt, idx) in options" :key="opt">'
    parts[#parts + 1] = '<button @click="toggle(opt)" '
        .. ':class="val.includes(opt) ? \'bg-amber-100 text-amber-800 border-amber-300\' : \'bg-white text-stone-600 border-stone-300\'" '
        .. 'class="px-2 py-0.5 rounded-full text-xs font-medium border transition-colors" '
        .. 'x-text="labels[idx] || opt"></button>'
    parts[#parts + 1] = '</template>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 6. button-group
-- ---------------------------------------------------------------------------

local function render_button_group(ctx)
    local err = require_path("button-group", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = "" end
    local options = parse_csv(ctx.attrs.options or "")
    local labels = parse_csv(ctx.attrs.labels or "")

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, options: %s, labels: %s, %s }',
        json_value(val), json_value(options), json_value(labels),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (select one)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="inline-flex rounded-md shadow-sm text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<template x-for="(opt, idx) in options" :key="opt">'
    parts[#parts + 1] = '<button @click="save(opt)" '
        .. ':class="val === opt ? \'bg-amber-700 text-white border-amber-700 z-10\' : \'bg-white text-stone-700 border-stone-300 hover:bg-stone-50\'" '
        .. 'class="px-3 py-1 border font-medium first:rounded-l-md last:rounded-r-md -ml-px first:ml-0 transition-colors focus:outline-hidden focus:ring-2 focus:ring-amber-500 focus:z-10" '
        .. 'x-text="labels[idx] || opt"></button>'
    parts[#parts + 1] = '</template>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 7. color-picker
-- ---------------------------------------------------------------------------

local DEFAULT_COLORS = "#ef4444,#f59e0b,#22c55e,#3b82f6,#8b5cf6,#ec4899,#6b7280,#000000"

local function render_color_picker(ctx)
    local err = require_path("color-picker", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = "" end
    local colors = parse_csv(ctx.attrs.colors or DEFAULT_COLORS)

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, colors: %s, %s }',
        json_value(val), json_value(colors),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (color)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="flex flex-wrap gap-1 py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<template x-for="c in colors" :key="c">'
    parts[#parts + 1] = '<button @click="save(c)" '
        .. ':style="\'background-color:\' + c" '
        .. ':class="val === c ? \'ring-2 ring-offset-1 ring-amber-500\' : \'\'" '
        .. 'class="w-6 h-6 rounded-full border border-stone-200 flex items-center justify-center transition-shadow focus:outline-hidden" '
        .. ':aria-label="\'Select color \' + c">'
        .. '<svg x-show="val === c" class="w-3 h-3 text-white" fill="none" stroke="currentColor" stroke-width="3" viewBox="0 0 24 24"><path d="M5 13l4 4L19 7"/></svg>'
        .. '</button>'
    parts[#parts + 1] = '</template>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 8. tags-input
-- ---------------------------------------------------------------------------

local function render_tags_input(ctx)
    local err = require_path("tags-input", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = {} end
    local placeholder = ctx.attrs.placeholder or "Add tag..."

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, input: \'\',' .. ' '
        .. 'add() { let t = this.input.trim(); if (t && !this.val.includes(t)) { let a = [...this.val, t]; this.save(a); } this.input = \'\'; }, '
        .. 'remove(i) { let a = [...this.val]; a.splice(i, 1); this.save(a); }, '
        .. '%s }',
        json_value(val),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (tags)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<div class="flex flex-wrap gap-1 mb-1">'
    parts[#parts + 1] = '<template x-for="(tag, i) in val" :key="i">'
    parts[#parts + 1] = '<span class="inline-flex items-center gap-0.5 px-2 py-0.5 bg-stone-100 text-stone-700 rounded text-xs">'
        .. '<span x-text="tag"></span>'
        .. '<button @click="remove(i)" class="text-stone-400 hover:text-red-600 font-bold">&times;</button>'
        .. '</span>'
    parts[#parts + 1] = '</template>'
    parts[#parts + 1] = '</div>'
    parts[#parts + 1] = string.format(
        '<input type="text" x-model="input" @keydown.enter.prevent="add()" placeholder="%s" '
        .. 'class="px-2 py-1 border border-stone-300 rounded text-sm w-40 focus:outline-hidden focus:ring-1 focus:ring-amber-500">',
        html_escape(placeholder)
    )
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 9. textarea
-- ---------------------------------------------------------------------------

local function render_textarea(ctx)
    local err = require_path("textarea", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = "" end
    local rows = ctx.attrs.rows or "3"
    local placeholder = ctx.attrs.placeholder or ""

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, timer: null, '
        .. 'debounced() { clearTimeout(this.timer); this.timer = setTimeout(() => this.save(this.val), 500); }, '
        .. '%s }',
        json_value(val),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (text)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = string.format(
        '<textarea x-model="val" @input="debounced()" rows="%s" placeholder="%s" '
        .. 'class="w-full px-2 py-1 border border-stone-300 rounded text-sm resize-y focus:outline-hidden focus:ring-1 focus:ring-amber-500"></textarea>',
        html_escape(rows), html_escape(placeholder)
    )
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 10. date-picker
-- ---------------------------------------------------------------------------

local function render_date_picker(ctx)
    local err = require_path("date-picker", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = "" end
    local label = ctx.attrs.label

    local xdata = build_xdata(ctx, val)

    local title_text = string.format("Edit: %s (date)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="inline-flex items-center gap-2 text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    if label then
        parts[#parts + 1] = string.format('<span class="text-stone-600">%s</span>', html_escape(label))
    end
    parts[#parts + 1] = '<input type="date" :value="val || \'\'" @change="save($event.target.value)" '
        .. 'class="px-2 py-1 border border-stone-300 rounded text-sm font-mono focus:outline-hidden focus:ring-1 focus:ring-amber-500">'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 11. date-range
-- ---------------------------------------------------------------------------

local function render_date_range(ctx)
    local err = require_path("date-range", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = {} end
    local start_label = ctx.attrs["start-label"] or "From"
    local end_label = ctx.attrs["end-label"] or "To"

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, '
        .. 'saveRange(key, v) { let obj = Object.assign({}, this.val || {}); obj[key] = v; this.save(obj); }, '
        .. '%s }',
        json_value(val),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (date range)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="flex flex-wrap items-center gap-2 text-sm py-1.5 max-w-full">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = string.format('<span class="text-stone-600 shrink-0">%s</span>', html_escape(start_label))
    parts[#parts + 1] = '<input type="date" :value="(val && val.start) || \'\'" @change="saveRange(\'start\', $event.target.value)" '
        .. 'class="px-2 py-1 border border-stone-300 rounded text-sm font-mono focus:outline-hidden focus:ring-1 focus:ring-amber-500 min-w-0">'
    parts[#parts + 1] = string.format('<span class="text-stone-600 shrink-0">%s</span>', html_escape(end_label))
    parts[#parts + 1] = '<input type="date" :value="(val && val.end) || \'\'" @change="saveRange(\'end\', $event.target.value)" '
        .. 'class="px-2 py-1 border border-stone-300 rounded text-sm font-mono focus:outline-hidden focus:ring-1 focus:ring-amber-500 min-w-0">'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 12. status-badge
-- ---------------------------------------------------------------------------

local function render_status_badge(ctx)
    local err = require_path("status-badge", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = "" end
    local options = parse_csv(ctx.attrs.options or "")
    local colors = parse_csv(ctx.attrs.colors or "#9ca3af,#f59e0b,#22c55e")
    local labels = parse_csv(ctx.attrs.labels or "")

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, options: %s, colors: %s, labels: %s, '
        .. 'next() { let o = Array.isArray(this.options) ? this.options : []; let i = o.indexOf(this.val); let n = (i + 1) %% o.length; if (o[n] != null) this.save(o[n]); }, '
        .. 'getColor() { let o = Array.isArray(this.options) ? this.options : []; let c = Array.isArray(this.colors) ? this.colors : []; let i = o.indexOf(this.val); return i >= 0 ? (c[i] || c[0] || "#9ca3af") : (c[0] || "#9ca3af"); }, '
        .. 'getLabel() { let o = Array.isArray(this.options) ? this.options : []; let l = Array.isArray(this.labels) ? this.labels : []; let i = o.indexOf(this.val); return i >= 0 ? (l[i] || o[i]) : (this.val || l[0] || o[0] || ""); }, '
        .. '%s }',
        json_value(val), json_value(options), json_value(colors), json_value(labels),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (status)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="inline-flex items-center gap-1 py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<button @click="next()" '
        .. ':style="\'background-color:\' + getColor() + \'20; color:\' + getColor() + \'; border-color:\' + getColor()" '
        .. 'class="px-2 py-0.5 rounded-full text-xs font-semibold border cursor-pointer transition-colors" '
        .. 'x-text="getLabel()"></button>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 13. progress-input
-- ---------------------------------------------------------------------------

local function render_progress_input(ctx)
    local err = require_path("progress-input", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = 0 end
    local label = ctx.attrs.label or "Progress"

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, '
        .. 'setFromClick(e) { let rect = e.currentTarget.getBoundingClientRect(); let pct = Math.round(((e.clientX - rect.left) / rect.width) * 100); pct = Math.max(0, Math.min(100, pct)); this.save(pct); }, '
        .. '%s }',
        json_value(tonumber(val) or 0),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (progress %%)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<div class="flex items-center gap-2 mb-0.5">'
    parts[#parts + 1] = string.format('<span class="text-stone-600">%s</span>', html_escape(label))
    parts[#parts + 1] = '<span class="font-mono font-bold text-xs" x-text="(val || 0) + \'%\'"></span>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    parts[#parts + 1] = '<div @click="setFromClick($event)" class="bg-stone-200 rounded-full h-3 cursor-pointer overflow-hidden">'
        .. '<div class="bg-amber-600 h-full rounded-full transition-all" :style="\'width:\' + (val || 0) + \'%\'"></div>'
        .. '</div>'
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 14. key-value
-- ---------------------------------------------------------------------------

local function render_key_value(ctx)
    local err = require_path("key-value", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = {} end

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, newKey: \'\', newVal: \'\', '
        .. 'addPair() { if (!this.newKey.trim()) return; let obj = Object.assign({}, this.val || {}); obj[this.newKey.trim()] = this.newVal; this.save(obj); this.newKey = \'\'; this.newVal = \'\'; }, '
        .. 'removePair(k) { let obj = Object.assign({}, this.val || {}); delete obj[k]; this.save(obj); }, '
        .. 'entries() { return Object.entries(this.val || {}); }, '
        .. '%s }',
        json_value(val),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (key-value pairs)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<template x-for="[k,v] in entries()" :key="k">'
    parts[#parts + 1] = '<div class="flex items-center gap-1 mb-1">'
        .. '<span class="font-mono text-xs bg-stone-100 px-1.5 py-0.5 rounded" x-text="k"></span>'
        .. '<span class="text-stone-400">=</span>'
        .. '<span class="font-mono text-xs" x-text="v"></span>'
        .. '<button @click="removePair(k)" class="text-stone-400 hover:text-red-600 text-xs">&times;</button>'
        .. '</div>'
    parts[#parts + 1] = '</template>'
    parts[#parts + 1] = '<div class="flex items-center gap-1 mt-1">'
        .. '<input type="text" x-model="newKey" placeholder="key" class="px-1.5 py-0.5 border border-stone-300 rounded text-xs w-20 focus:outline-hidden focus:ring-1 focus:ring-amber-500">'
        .. '<input type="text" x-model="newVal" placeholder="value" @keydown.enter.prevent="addPair()" class="px-1.5 py-0.5 border border-stone-300 rounded text-xs w-28 focus:outline-hidden focus:ring-1 focus:ring-amber-500">'
        .. '<button @click="addPair()" class="px-1.5 py-0.5 bg-amber-700 text-white rounded text-xs hover:bg-amber-800">+</button>'
        .. '</div>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 15. checklist
-- ---------------------------------------------------------------------------

local function render_checklist(ctx)
    local err = require_path("checklist", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = {} end

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, newItem: \'\', '
        .. 'addItem() { if (!this.newItem.trim()) return; let a = [...(this.val || []), {text: this.newItem.trim(), done: false}]; this.save(a); this.newItem = \'\'; }, '
        .. 'toggleItem(i) { let a = JSON.parse(JSON.stringify(this.val || [])); a[i].done = !a[i].done; this.save(a); }, '
        .. 'removeItem(i) { let a = [...(this.val || [])]; a.splice(i, 1); this.save(a); }, '
        .. '%s }',
        json_value(val),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (checklist)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<template x-for="(item, i) in (val || [])" :key="i">'
    parts[#parts + 1] = '<div class="flex items-center gap-1.5 mb-1">'
        .. '<input type="checkbox" :checked="item.done" @change="toggleItem(i)" '
        .. 'class="rounded border-stone-300 text-amber-600 focus:ring-amber-500 h-4 w-4">'
        .. '<span :class="item.done ? \'line-through text-stone-400\' : \'text-stone-700\'" x-text="item.text" class="flex-1"></span>'
        .. '<button @click="removeItem(i)" class="text-stone-400 hover:text-red-600 text-xs">&times;</button>'
        .. '</div>'
    parts[#parts + 1] = '</template>'
    parts[#parts + 1] = '<div class="flex items-center gap-1 mt-1">'
        .. '<input type="text" x-model="newItem" @keydown.enter.prevent="addItem()" placeholder="Add item..." '
        .. 'class="px-2 py-0.5 border border-stone-300 rounded text-xs flex-1 focus:outline-hidden focus:ring-1 focus:ring-amber-500">'
        .. '<button @click="addItem()" class="px-1.5 py-0.5 bg-amber-700 text-white rounded text-xs hover:bg-amber-800">+</button>'
        .. '</div>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 16. url-input
-- ---------------------------------------------------------------------------

local function render_url_input(ctx)
    local err = require_path("url-input", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = "" end
    local placeholder = ctx.attrs.placeholder or "https://..."
    local label = ctx.attrs.label

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, timer: null, valid: false, '
        .. 'debounced() { clearTimeout(this.timer); try { new URL(this.val); this.valid = true; } catch { this.valid = false; } this.timer = setTimeout(() => { if (this.valid) this.save(this.val); }, 500); }, '
        .. 'checkValid() { try { new URL(this.val); this.valid = true; } catch { this.valid = false; } }, '
        .. '%s }',
        json_value(val),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (URL)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" x-init="checkValid()" class="text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = '<div class="flex items-center gap-1">'
    if label then
        parts[#parts + 1] = string.format('<span class="text-stone-600">%s</span>', html_escape(label))
    end
    parts[#parts + 1] = string.format(
        '<input type="url" x-model="val" @input="debounced()" placeholder="%s" '
        .. 'class="px-2 py-1 border border-stone-300 rounded text-sm font-mono flex-1 focus:outline-hidden focus:ring-1 focus:ring-amber-500">',
        html_escape(placeholder)
    )
    parts[#parts + 1] = '<a x-show="valid" :href="val" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-800" title="Open link">'
        .. '<svg class="w-4 h-4" fill="none" stroke="currentColor" stroke-width="2" viewBox="0 0 24 24"><path d="M18 13v6a2 2 0 01-2 2H5a2 2 0 01-2-2V8a2 2 0 012-2h6M15 3h6v6M10 14L21 3"/></svg>'
        .. '</a>'
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- 17. markdown (monospace textarea)
-- ---------------------------------------------------------------------------

local function render_markdown(ctx)
    local err = require_path("markdown", ctx)
    if err then return err end

    local val = get_nested(ctx.value, ctx.attrs.path)
    if val == nil then val = "" end
    local rows = ctx.attrs.rows or "5"
    local placeholder = ctx.attrs.placeholder or "Write markdown..."

    local xdata = string.format(
        '{ val: %s, saving: false, saved: false, timer: null, '
        .. 'debounced() { clearTimeout(this.timer); this.timer = setTimeout(() => this.save(this.val), 500); }, '
        .. '%s }',
        json_value(val),
        build_save_fn(ctx)
    )

    local title_text = string.format("Edit: %s (markdown)", ctx.attrs.path)
    local parts = {}
    parts[#parts + 1] = string.format('<div title="%s" x-data="%s" class="text-sm py-1.5">', html_escape(title_text), html_escape(xdata))
    parts[#parts + 1] = string.format(
        '<textarea x-model="val" @input="debounced()" rows="%s" placeholder="%s" '
        .. 'class="w-full px-2 py-1 border border-stone-300 rounded text-sm font-mono resize-y focus:outline-hidden focus:ring-1 focus:ring-amber-500"></textarea>',
        html_escape(rows), html_escape(placeholder)
    )
    parts[#parts + 1] = save_indicators()
    parts[#parts + 1] = '</div>'
    return table.concat(parts, "\n")
end

-- ---------------------------------------------------------------------------
-- Plugin initialization
-- ---------------------------------------------------------------------------

function init()
    -- Inject the shared save helper script once per page
    mah.inject("page_bottom", render_save_helper)

    -- Register all 17 shortcodes

    mah.shortcode({
        name = "slider",
        label = "Slider",
        render = render_slider,
        description = "A numeric slider input for editing a meta field value. Displays the current value and saves changes immediately when the slider is released.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'settings.volume')" },
            { name = "min", type = "number", default = "0", description = "Minimum slider value" },
            { name = "max", type = "number", default = "100", description = "Maximum slider value" },
            { name = "step", type = "number", default = "1", description = "Step increment between values" },
            { name = "label", type = "string", description = "Optional label displayed before the slider" },
        },
        examples = {
            { title = "Basic slider", code = '[plugin:meta-editors:slider path="review.rating"]', example_data = {review={rating=50}} },
            { title = "Custom range with step", code = '[plugin:meta-editors:slider path="settings.volume" min="0" max="100" step="5"]', example_data = {settings={volume=65}} },
            { title = "Labeled slider", code = '[plugin:meta-editors:slider path="settings.brightness" min="0" max="255" label="Brightness"]', example_data = {settings={brightness=180}} },
        },
        notes = {
            "Changes are saved immediately when the slider is released (on change, not on input).",
            "The current numeric value is displayed to the left of the slider, and the max value to the right.",
        },
    })

    mah.shortcode({
        name = "stepper",
        label = "Stepper",
        render = render_stepper,
        description = "Increment/decrement buttons for editing a numeric meta field. The value is clamped between min and max.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'inventory.count')" },
            { name = "min", type = "number", default = "0", description = "Minimum allowed value" },
            { name = "max", type = "number", default = "100", description = "Maximum allowed value" },
            { name = "step", type = "number", default = "1", description = "Amount to increment or decrement per click" },
        },
        examples = {
            { title = "Basic stepper", code = '[plugin:meta-editors:stepper path="inventory.count"]', example_data = {inventory={count=7}} },
            { title = "Custom range", code = '[plugin:meta-editors:stepper path="settings.priority" min="1" max="10"]', example_data = {settings={priority=5}} },
            { title = "Large steps", code = '[plugin:meta-editors:stepper path="budget.amount" min="0" max="10000" step="100"]', example_data = {budget={amount=2500}} },
        },
        notes = {
            "The minus button is disabled when the value reaches min; the plus button is disabled at max.",
            "Each click saves immediately.",
        },
    })

    mah.shortcode({
        name = "star-rating",
        label = "Star Rating",
        render = render_star_rating,
        description = "A clickable star rating widget. Click a star to set the rating, or click the current rating again to reset to zero.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'review.rating')" },
            { name = "max", type = "number", default = "5", description = "Number of stars to display" },
        },
        examples = {
            { title = "Default 5-star rating", code = '[plugin:meta-editors:star-rating path="review.rating"]', example_data = {review={rating=4}} },
            { title = "10-star rating", code = '[plugin:meta-editors:star-rating path="review.score" max="10"]', example_data = {review={score=7}} },
        },
        notes = {
            "Clicking the currently selected star resets the rating to 0.",
            "Stars highlight on hover to preview the selection.",
        },
    })

    mah.shortcode({
        name = "toggle",
        label = "Toggle",
        render = render_toggle,
        description = "A boolean toggle switch for editing a true/false meta field. Click to flip between on and off.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'settings.notifications')" },
            { name = "label", type = "string", description = "Optional label displayed before the toggle" },
        },
        examples = {
            { title = "Basic toggle", code = '[plugin:meta-editors:toggle path="settings.notifications"]', example_data = {settings={notifications=true}} },
            { title = "Labeled toggle", code = '[plugin:meta-editors:toggle path="settings.darkMode" label="Dark Mode"]', example_data = {settings={darkMode=false}} },
        },
        notes = {
            "The toggle stores a boolean value (true/false).",
            "Changes are saved immediately on click.",
        },
    })

    mah.shortcode({
        name = "multi-select",
        label = "Multi Select",
        render = render_multi_select,
        description = "Toggleable pill chips for selecting multiple values from a predefined set. The selected values are stored as a JSON array.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'project.tags')" },
            { name = "options", type = "CSV", required = true, description = "Comma-separated list of selectable values" },
            { name = "labels", type = "CSV", description = "Comma-separated display labels corresponding to each option (defaults to option values)" },
        },
        examples = {
            { title = "Basic multi-select", code = '[plugin:meta-editors:multi-select path="project.tags" options="frontend,backend,design,devops"]', example_data = {project={tags={"frontend","design"}}} },
            { title = "With custom labels", code = '[plugin:meta-editors:multi-select path="recipe.diet" options="gf,df,v,vg" labels="Gluten Free,Dairy Free,Vegetarian,Vegan"]', example_data = {recipe={diet={"gf","v"}}} },
        },
        notes = {
            "Clicking a selected pill deselects it; clicking an unselected pill adds it.",
            "The stored value is a JSON array of selected option strings.",
        },
    })

    mah.shortcode({
        name = "button-group",
        label = "Button Group",
        render = render_button_group,
        description = "A single-select button group for choosing one value from a set of options. Buttons are displayed inline as a segmented control.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'settings.theme')" },
            { name = "options", type = "CSV", required = true, description = "Comma-separated list of selectable values" },
            { name = "labels", type = "CSV", description = "Comma-separated display labels corresponding to each option (defaults to option values)" },
        },
        examples = {
            { title = "Basic button group", code = '[plugin:meta-editors:button-group path="settings.priority" options="low,medium,high"]', example_data = {settings={priority="medium"}} },
            { title = "With custom labels", code = '[plugin:meta-editors:button-group path="settings.size" options="sm,md,lg,xl" labels="Small,Medium,Large,Extra Large"]', example_data = {settings={size="md"}} },
        },
        notes = {
            "Only one option can be selected at a time.",
            "The stored value is a single string matching the selected option.",
        },
    })

    mah.shortcode({
        name = "color-picker",
        label = "Color Picker",
        render = render_color_picker,
        description = "A color swatch palette for picking a hex color value. Displays circular color buttons with a checkmark on the selected color.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'display.accentColor')" },
            { name = "colors", type = "CSV", default = "#ef4444,#f59e0b,#22c55e,#3b82f6,#8b5cf6,#ec4899,#6b7280,#000000", description = "Comma-separated list of hex color values to display as swatches" },
        },
        examples = {
            { title = "Default palette", code = '[plugin:meta-editors:color-picker path="display.accentColor"]', example_data = {display={accentColor="#3b82f6"}} },
            { title = "Custom palette", code = '[plugin:meta-editors:color-picker path="label.color" colors="#dc2626,#ea580c,#ca8a04,#16a34a,#2563eb,#7c3aed"]', example_data = {label={color="#2563eb"}} },
        },
        notes = {
            "The stored value is a hex color string (e.g. '#3b82f6').",
            "A white checkmark appears inside the selected swatch.",
        },
    })

    mah.shortcode({
        name = "tags-input",
        label = "Tags Input",
        render = render_tags_input,
        description = "An input field for adding and removing string tags. Tags are displayed as removable pills and stored as a JSON array.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'article.keywords')" },
            { name = "placeholder", type = "string", default = "Add tag...", description = "Placeholder text for the input field" },
        },
        examples = {
            { title = "Basic tags input", code = '[plugin:meta-editors:tags-input path="article.keywords"]', example_data = {article={keywords={"lua","plugins","shortcodes"}}} },
            { title = "Custom placeholder", code = '[plugin:meta-editors:tags-input path="project.technologies" placeholder="Add technology..."]', example_data = {project={technologies={"Go","TypeScript"}}} },
        },
        notes = {
            "Press Enter to add a tag. Duplicate tags are ignored.",
            "Click the x button on a tag pill to remove it.",
            "The stored value is a JSON array of strings.",
        },
    })

    mah.shortcode({
        name = "textarea",
        label = "Textarea",
        render = render_textarea,
        description = "A resizable textarea for editing longer text values. Auto-saves with a 500ms debounce after the user stops typing.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'notes.description')" },
            { name = "rows", type = "number", default = "3", description = "Number of visible text rows" },
            { name = "placeholder", type = "string", default = "", description = "Placeholder text shown when the field is empty" },
        },
        examples = {
            { title = "Basic textarea", code = '[plugin:meta-editors:textarea path="notes.description"]', example_data = {notes={description="Sample description text"}} },
            { title = "Taller with placeholder", code = '[plugin:meta-editors:textarea path="review.comments" rows="6" placeholder="Write your review..."]', example_data = {review={comments="This is a review comment"}} },
        },
        notes = {
            "Saves automatically 500ms after the user stops typing (debounced).",
            "The textarea is vertically resizable.",
        },
    })

    mah.shortcode({
        name = "date-picker",
        label = "Date Picker",
        render = render_date_picker,
        description = "A native date input field for editing a date meta field. Saves the selected date as a string in YYYY-MM-DD format.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'event.startDate')" },
            { name = "label", type = "string", description = "Optional label displayed before the date input" },
        },
        examples = {
            { title = "Basic date picker", code = '[plugin:meta-editors:date-picker path="event.startDate"]', example_data = {event={startDate="2024-06-15"}} },
            { title = "Labeled date picker", code = '[plugin:meta-editors:date-picker path="task.deadline" label="Deadline"]', example_data = {task={deadline="2025-01-31"}} },
        },
        notes = {
            "Uses the browser's native date picker.",
            "The stored value is a date string in YYYY-MM-DD format.",
        },
    })

    mah.shortcode({
        name = "date-range",
        label = "Date Range",
        render = render_date_range,
        description = "A pair of date inputs for editing a start and end date. Stores the values as a JSON object with 'start' and 'end' keys.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'event.dates')" },
            { name = "start-label", type = "string", default = "From", description = "Label displayed before the start date input" },
            { name = "end-label", type = "string", default = "To", description = "Label displayed before the end date input" },
        },
        examples = {
            { title = "Basic date range", code = '[plugin:meta-editors:date-range path="event.dates"]', example_data = {event={dates={start="2024-06-15",["end"]="2024-06-20"}}} },
            { title = "Custom labels", code = '[plugin:meta-editors:date-range path="project.timeline" start-label="Start" end-label="End"]', example_data = {project={timeline={start="2025-01-01",["end"]="2025-06-30"}}} },
        },
        notes = {
            "The stored value is a JSON object: {\"start\": \"YYYY-MM-DD\", \"end\": \"YYYY-MM-DD\"}.",
            "Each date input saves independently when changed.",
        },
    })

    mah.shortcode({
        name = "status-badge",
        label = "Status Badge",
        render = render_status_badge,
        description = "A clickable status badge that cycles through a set of predefined statuses. Each status can have its own color and display label.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'task.status')" },
            { name = "options", type = "CSV", required = true, description = "Comma-separated list of status values to cycle through" },
            { name = "colors", type = "CSV", default = "#9ca3af,#f59e0b,#22c55e", description = "Comma-separated hex colors for each status (matched by index)" },
            { name = "labels", type = "CSV", description = "Comma-separated display labels for each status (defaults to option values)" },
        },
        examples = {
            { title = "Task status", code = '[plugin:meta-editors:status-badge path="task.status" options="todo,in_progress,done" colors="#9ca3af,#f59e0b,#22c55e" labels="To Do,In Progress,Done"]', example_data = {task={status="in_progress"}} },
            { title = "Priority badge", code = '[plugin:meta-editors:status-badge path="issue.priority" options="low,medium,high,critical" colors="#6b7280,#3b82f6,#f59e0b,#ef4444"]', example_data = {issue={priority="medium"}} },
        },
        notes = {
            "Click the badge to advance to the next status in the cycle.",
            "After the last status, it wraps around to the first.",
            "The badge background uses a light tint of the status color.",
        },
    })

    mah.shortcode({
        name = "progress-input",
        label = "Progress Input",
        render = render_progress_input,
        description = "A clickable progress bar for setting a percentage value (0-100). Click anywhere on the bar to set the progress.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'task.completion')" },
            { name = "label", type = "string", default = "Progress", description = "Label displayed above the progress bar" },
        },
        examples = {
            { title = "Basic progress bar", code = '[plugin:meta-editors:progress-input path="task.completion"]', example_data = {task={completion=65}} },
            { title = "Custom label", code = '[plugin:meta-editors:progress-input path="course.progress" label="Course Progress"]', example_data = {course={progress=40}} },
        },
        notes = {
            "Click position on the bar determines the percentage (0-100).",
            "The stored value is an integer percentage.",
        },
    })

    mah.shortcode({
        name = "key-value",
        label = "Key-Value Editor",
        render = render_key_value,
        description = "An editor for managing key-value pairs stored as a JSON object. Supports adding new pairs and removing existing ones.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'config.env')" },
        },
        examples = {
            { title = "Environment variables", code = '[plugin:meta-editors:key-value path="config.env"]', example_data = {config={env={NODE_ENV="production",PORT="3000"}}} },
            { title = "Custom metadata", code = '[plugin:meta-editors:key-value path="contact.socialLinks"]', example_data = {contact={socialLinks={github="octocat",twitter="example"}}} },
        },
        notes = {
            "Type a key and value, then press Enter or click + to add the pair.",
            "Click x next to a pair to remove it.",
            "The stored value is a JSON object with string keys and values.",
        },
    })

    mah.shortcode({
        name = "checklist",
        label = "Checklist",
        render = render_checklist,
        description = "A checklist with checkboxes for managing a list of items. Each item has a text label and a done/not-done state.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'task.steps')" },
        },
        examples = {
            { title = "Task checklist", code = '[plugin:meta-editors:checklist path="task.steps"]', example_data = {task={steps={{text="Design schema",done=true},{text="Write tests",done=false},{text="Implement",done=false}}}} },
            { title = "Shopping list", code = '[plugin:meta-editors:checklist path="shopping.items"]', example_data = {shopping={items={{text="Eggs",done=true},{text="Milk",done=false}}}} },
        },
        notes = {
            "Type an item and press Enter or click + to add it.",
            "Click a checkbox to toggle its done state. Completed items show strikethrough text.",
            "Click x to remove an item.",
            "The stored value is a JSON array of objects: [{\"text\": \"...\", \"done\": true/false}, ...].",
        },
    })

    mah.shortcode({
        name = "url-input",
        label = "URL Input",
        render = render_url_input,
        description = "A URL input field with real-time validation and an open-link button. Auto-saves valid URLs with a 500ms debounce.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'contact.website')" },
            { name = "placeholder", type = "string", default = "https://...", description = "Placeholder text for the input field" },
            { name = "label", type = "string", description = "Optional label displayed before the input" },
        },
        examples = {
            { title = "Basic URL input", code = '[plugin:meta-editors:url-input path="contact.website"]', example_data = {contact={website="https://example.com"}} },
            { title = "Labeled with placeholder", code = '[plugin:meta-editors:url-input path="project.repository" label="Repository" placeholder="https://github.com/..."]', example_data = {project={repository="https://github.com/example/repo"}} },
        },
        notes = {
            "Only valid URLs are saved (validated via the URL constructor).",
            "A clickable link icon appears when the URL is valid, opening the link in a new tab.",
            "Saves automatically 500ms after the user stops typing (debounced).",
        },
    })

    mah.shortcode({
        name = "markdown",
        label = "Markdown Editor",
        render = render_markdown,
        description = "A monospace textarea for editing markdown or code content. Auto-saves with a 500ms debounce after the user stops typing.",
        attrs = {
            { name = "path", type = "string", required = true, description = "Dot-path to the meta field (e.g. 'notes.body')" },
            { name = "rows", type = "number", default = "5", description = "Number of visible text rows" },
            { name = "placeholder", type = "string", default = "Write markdown...", description = "Placeholder text shown when the field is empty" },
        },
        examples = {
            { title = "Basic markdown editor", code = '[plugin:meta-editors:markdown path="notes.body"]', example_data = {notes={body="# Hello\nSample **markdown** content."}} },
            { title = "Taller with custom placeholder", code = '[plugin:meta-editors:markdown path="project.readme" rows="10" placeholder="# Project Title"]', example_data = {project={readme="# Project\nDescription here."}} },
        },
        notes = {
            "Uses a monospace font to distinguish it from the regular textarea shortcode.",
            "Saves automatically 500ms after the user stops typing (debounced).",
            "The textarea is vertically resizable.",
        },
    })

    -- -----------------------------------------------------------------------
    -- Pattern-matched automatic metadata editors (mah.meta_editor)
    -- -----------------------------------------------------------------------
    local EDITOR_SCRIPTS = { "meta-editors.js" }
    local EDITOR_STYLES = { "meta-editors.css" }
    local SWATCH_COLORS = {
        "#b45309", "#dc2626", "#d97706", "#16a34a",
        "#0f766e", "#2563eb", "#7c3aed", "#db2777",
        "#57534e", "#1c1917",
    }

    mah.meta_editor({
        type = "star-rating",
        label = "Star Rating",
        description = "Interactive keyboard-accessible star rating control.",
        priority = 10,
        match = {
            paths = { "rating", "*.rating" },
            value_types = { "number", "integer", "null" },
        },
        ui = {
            layout = "inline",
            allow_raw_toggle = true,
        },
        scripts = EDITOR_SCRIPTS,
        styles = EDITOR_STYLES,
        render = function(ctx)
            local max = 5
            if type(ctx.schema) == "table" and type(ctx.schema.maximum) == "number" then
                local m = math.floor(ctx.schema.maximum)
                if m >= 1 and m <= 10 then max = m end
            end
            local label = html_escape(ctx.field_label or ctx.field_path or "Rating")
            local ro_attr = ctx.read_only and ' data-me-read-only="true"' or ''
            local dis_attr = ctx.read_only and ' disabled' or ''
            local parts = {}
            parts[#parts + 1] = string.format('<div class="pme-stars-wrap"%s>', ro_attr)
            parts[#parts + 1] = string.format('<div class="pme-stars-group" role="radiogroup" aria-label="%s">', label)
            for i = 1, max do
                parts[#parts + 1] = string.format(
                    '<button type="button" class="pme-star-btn" role="radio" aria-checked="false" aria-label="%d of %d stars" tabindex="%d"%s>'
                    .. '<svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">'
                    .. '<path d="M10 1.5l2.5 5.1 5.6.8-4.05 3.95.96 5.58L10 14.3l-5.01 2.63.96-5.58L1.9 7.4l5.6-.8L10 1.5z"/>'
                    .. '</svg></button>',
                    i, max, i == 1 and 0 or -1, dis_attr
                )
            end
            parts[#parts + 1] = '</div>'
            parts[#parts + 1] = '<span class="pme-star-readout" aria-live="polite">Not rated</span>'
            parts[#parts + 1] = string.format('<button type="button" class="pme-star-clear" hidden%s>Clear</button>', dis_attr)
            parts[#parts + 1] = '</div>'
            return table.concat(parts, "\n")
        end,
    })

    mah.meta_editor({
        type = "color-swatch",
        label = "Color Swatch",
        description = "Curated swatch palette paired with native color picker and validated hex input.",
        priority = 10,
        match = {
            paths = { "color", "*.color", "*_color", "accent_color" },
            value_types = { "string", "null" },
        },
        ui = {
            layout = "card",
            accent_color = "#b45309",
            allow_raw_toggle = true,
        },
        scripts = EDITOR_SCRIPTS,
        styles = EDITOR_STYLES,
        render = function(ctx)
            local ro_attr = ctx.read_only and ' data-me-read-only="true"' or ''
            local dis_attr = ctx.read_only and ' disabled' or ''
            local ro_input = ctx.read_only and ' readonly' or ''
            local eid = html_escape(ctx.editor_id or "pme_color")
            local label = html_escape(ctx.field_label or ctx.field_path or "Color")
            local cur = type(ctx.value) == "string" and html_escape(ctx.value) or ""

            local parts = {}
            parts[#parts + 1] = string.format('<div class="pme-color-root"%s>', ro_attr)
            parts[#parts + 1] = '<div class="pme-color-palette" role="group" aria-label="Color presets">'
            for _, c in ipairs(SWATCH_COLORS) do
                parts[#parts + 1] = string.format(
                    '<button type="button" class="pme-swatch-btn" data-color="%s" aria-label="Choose color %s" aria-pressed="false" style="background-color:%s"%s>'
                    .. '<svg style="display:none" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#ffffff" stroke-width="3" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>'
                    .. '</button>',
                    c, c, c, dis_attr
                )
            end
            parts[#parts + 1] = '</div>'
            parts[#parts + 1] = '<div class="pme-color-controls">'
            parts[#parts + 1] = '<span class="pme-color-preview" aria-hidden="true"></span>'
            parts[#parts + 1] = string.format(
                '<input type="color" class="pme-color-picker" aria-label="%s color picker" value="#b45309"%s>',
                label, dis_attr
            )
            parts[#parts + 1] = string.format(
                '<input type="text" id="%s-hex" class="pme-color-hex" value="%s" placeholder="#b45309" autocomplete="off" aria-label="%s hex value"%s>',
                eid, cur, label, ro_input
            )
            parts[#parts + 1] = '</div>'
            parts[#parts + 1] = '</div>'
            return table.concat(parts, "\n")
        end,
    })

    mah.meta_editor({
        type = "geo-coords",
        label = "Geo Coordinates",
        description = "Coordinate pair editor with paste support, OpenStreetMap link, and bounds validation.",
        priority = 20,
        match = {
            object_keys = { "lat", "lng" },
        },
        ui = {
            layout = "card",
            hide_label = true,
            accent_color = "#0f766e",
            min_height = "116px",
            allow_raw_toggle = true,
        },
        scripts = EDITOR_SCRIPTS,
        styles = EDITOR_STYLES,
        render = function(ctx)
            local ro_attr = ctx.read_only and ' data-me-read-only="true"' or ''
            local ro_input = ctx.read_only and ' readonly' or ''
            local eid = html_escape(ctx.editor_id or "pme_geo")
            local title = html_escape(ctx.field_label or ctx.field_path or "Location")
            local req_mark = ctx.required and '<span class="text-red-500 ml-1" aria-hidden="true">*</span>' or ''
            local lat_str, lng_str = "", ""
            if type(ctx.value) == "table" then
                if ctx.value.lat ~= nil then lat_str = html_escape(tostring(ctx.value.lat)) end
                if ctx.value.lng ~= nil then lng_str = html_escape(tostring(ctx.value.lng)) end
            end

            local parts = {}
            parts[#parts + 1] = string.format('<div class="pme-geo-root"%s>', ro_attr)
            parts[#parts + 1] = '<div class="pme-geo-header">'
            parts[#parts + 1] = string.format('<div class="pme-geo-title">%s%s</div>', title, req_mark)
            parts[#parts + 1] = '<a class="pme-geo-map-link" href="https://www.openstreetmap.org/" target="_blank" rel="noopener noreferrer" hidden>View on OpenStreetMap</a>'
            parts[#parts + 1] = '</div>'
            parts[#parts + 1] = '<div class="pme-geo-grid">'
            parts[#parts + 1] = string.format(
                '<div class="pme-geo-field"><label class="pme-geo-label" for="%s-lat">Latitude (-90 to 90)</label>'
                .. '<input type="text" inputmode="decimal" id="%s-lat" class="pme-geo-input pme-geo-lat" value="%s" placeholder="48.8566" autocomplete="off"%s></div>',
                eid, eid, lat_str, ro_input
            )
            parts[#parts + 1] = string.format(
                '<div class="pme-geo-field"><label class="pme-geo-label" for="%s-lng">Longitude (-180 to 180)</label>'
                .. '<input type="text" inputmode="decimal" id="%s-lng" class="pme-geo-input pme-geo-lng" value="%s" placeholder="2.3522" autocomplete="off"%s></div>',
                eid, eid, lng_str, ro_input
            )
            parts[#parts + 1] = '</div>'
            parts[#parts + 1] = '<p class="pme-geo-hint">Tip: paste a &quot;lat, lng&quot; pair into either field.</p>'
            parts[#parts + 1] = '</div>'
            return table.concat(parts, "\n")
        end,
    })

    mah.meta_editor({
        type = "tag-chips",
        label = "Keyword Chips",
        description = "Interactive chip list for editing string arrays with keyboard focus management.",
        priority = 10,
        match = {
            paths = { "keywords", "*.keywords" },
            value_types = { "array", "null" },
        },
        ui = {
            layout = "full",
            allow_raw_toggle = true,
        },
        scripts = EDITOR_SCRIPTS,
        styles = EDITOR_STYLES,
        render = function(ctx)
            local ro_attr = ctx.read_only and ' data-me-read-only="true"' or ''
            local dis_attr = ctx.read_only and ' disabled' or ''
            local eid = html_escape(ctx.editor_id or "pme_chips")
            local label = html_escape(ctx.field_label or ctx.field_path or "Keywords")

            local parts = {}
            parts[#parts + 1] = string.format('<div class="pme-chips-root"%s>', ro_attr)
            parts[#parts + 1] = string.format('<div class="pme-chips-list" role="list" aria-label="%s items"></div>', label)
            parts[#parts + 1] = '<div class="pme-chips-input-row">'
            parts[#parts + 1] = string.format(
                '<input type="text" id="%s-add" class="pme-chips-input" placeholder="Add keyword and press Enter…" autocomplete="off" aria-label="Add item to %s"%s>',
                eid, label, dis_attr
            )
            parts[#parts + 1] = string.format('<button type="button" class="pme-chips-add"%s>Add</button>', dis_attr)
            parts[#parts + 1] = '</div>'
            parts[#parts + 1] = '</div>'
            return table.concat(parts, "\n")
        end,
    })
end
