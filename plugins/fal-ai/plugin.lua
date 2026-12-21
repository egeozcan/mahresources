-- FAL.AI Image Processing Plugin for mahresources
-- AI-powered image processing using fal.ai

plugin = {
    api_version = 1,
    capabilities = { "db:read", "db:write", "http", "image", "actions", "jobs", "pages" },
    -- Two host families, because the API and the media it produces are not the
    -- same service. `*.fal.run` / `fal.ai` cover submitting a job and polling it;
    -- `fal.media` is where the finished file lives, and downloading it is a
    -- second, separately-addressed request that get_result_url() aims
    -- create_resource_from_url / add_resource_version_from_url at.
    --
    -- The wildcard is deliberate rather than lazy. fal's CDN host carries a
    -- rotating version prefix — the documented upload format is
    -- `https://v3b.fal.media/files/b/{prefix}/{filename}` while the same page's
    -- fallback chain still names `v3.fal.media` and the bare `fal.media`, and
    -- live output schemas today return `images[].url` on both v3 and v3b. An
    -- exact list would break on the next roll; the registrable domain is the
    -- stable unit fal documents as its CDN.
    -- See https://fal.ai/docs/documentation/model-apis/fal-cdn
    --
    -- Not listed: storage.googleapis.com. It appears only in fal's curated
    -- `example_outputs` documentation assets, never in a real result payload,
    -- and declaring it would open every Google Cloud Storage bucket there is.
    network = {
        "queue.fal.run", "fal.run", "*.fal.run", "fal.ai", "*.fal.ai",
        "fal.media", "*.fal.media",
    },
    name = "fal-ai",
    label = "fal.ai",
    version = "1.6.0",
    description = "AI-powered image processing using current fal.ai models for generation, editing, color, restoration, upscaling, and vectorization.",
    settings = {
        { name = "api_key", type = "password", label = "FAL.AI API Key" },
    }
}

-- FAL.AI endpoints
local FAL_ENDPOINTS = {
    colorize = "fal-ai/ddcolor",
    clarity = "fal-ai/clarity-upscaler",
    crystal = "clarityai/crystal-upscaler",
    esrgan = "fal-ai/esrgan",
    creative = "fal-ai/creative-upscaler",
    seedvr = "fal-ai/seedvr/upscale/image",
    seedvr_seamless = "fal-ai/seedvr/upscale/image/seamless",
    bria = "bria/increase-resolution",
    bria_exact = "bria/upscale/image/exact",
    bria_creative = "bria/upscale/creative",
    recraft_crisp = "fal-ai/recraft/upscale/crisp",
    recraft_creative = "fal-ai/recraft/upscale/creative",
    nanobanana3_upsample = "google/nano-banana-3/upsample",
    topaz_precision = "topaz/upscale/image/precision",
    topaz_generative = "topaz/upscale/image/generative",
    topaz_creative = "topaz/upscale/image/creative",
    topaz_transparent = "topaz/upscale/image/transparent",
    topaz_restore = "topaz/restore/image",
    topaz_denoise = "topaz/denoise/image",
    topaz_sharpen = "topaz/sharpen/image",
    topaz_adjust = "topaz/adjust/image",
    restore = "fal-ai/image-apps-v2/photo-restoration",
    codeformer = "fal-ai/codeformer",
    nafnet_denoise = "fal-ai/nafnet/denoise",
    nafnet_deblur = "fal-ai/nafnet/deblur",
    aura_sr = "fal-ai/aura-sr",
    post_processing = "fal-ai/post-processing",
    flux2 = "fal-ai/flux-2/turbo/edit",
    flux2pro = "fal-ai/flux-2-pro/edit",
    flux2max = "fal-ai/flux-2-max/edit",
    flux2flash = "fal-ai/flux-2/flash/edit",
    flux2flex = "fal-ai/flux-2-flex/edit",
    flux1dev = "fal-ai/flux/dev/image-to-image",
    flux3 = "blackforestlabs/flux-3/edit-image",
    flux3klein = "blackforestlabs/flux-3/klein/edit-image",
    flux31 = "blackforestlabs/flux-3.1/edit-image",
    flux31_fast = "blackforestlabs/flux-3.1/fast/edit-image",
    nanobanana3 = "google/nano-banana-3/edit",
    nanobanana21 = "google/nano-banana-2.1/edit",
    krea3 = "krea/v3/edit",
    nanobanana2 = "fal-ai/nano-banana-2/edit",
    nanobananapro = "fal-ai/nano-banana-pro/edit",
    gptimage26_flare = "openai/gpt-image-2.6/flare/edit",
    gptimage26_sunburst = "openai/gpt-image-2.6/sunburst/edit",
    gptimage25_flare = "openai/gpt-image-2.5/flare/edit",
    gptimage25_sunburst = "openai/gpt-image-2.5/sunburst/edit",
    gptimage2 = "openai/gpt-image-2/edit",
    qwen3 = "alibaba/qwen-image-3/edit",
    mai27 = "microsoft/mai-image-2.7/edit",
    mai27_flash = "microsoft/mai-image-2.7/flash/edit",
    ideogram_v46 = "ideogram/v4.6/edit",
    ideogram_v4 = "ideogram/v4/image-to-image",
    seedream55 = "bytedance/seedream/v5.5/edit",
    seedream5lite = "bytedance/seedream/v5/lite/edit",
    seedream5 = "bytedance/seedream/v5/pro/edit",
    grok2 = "xai/grok-imagine-image/v2.0/edit",
    muse2 = "meta/muse-image-2/edit",
    muse = "meta/muse-image/edit",
    fibo2 = "bria/fibo-2/edit",
    fibo15 = "bria/fibo-edit-1.5/edit",
    minimax_h3 = "minimax/h3-image/edit",
    kling4 = "kling/v4/image-to-image",
    nanobanana_lite = "google/nano-banana-lite/edit",
    vectorize = "fal-ai/recraft/vectorize",
    recraft_vectorize_pro = "recraft/vectorize/pro",
    ideogram_vector = "ideogram/vector/image-to-vector",
    nanobanana3_generate = "google/nano-banana-3",
    nanobanana2_generate = "fal-ai/nano-banana-2",
    nanobanana21_generate = "google/nano-banana-2.1",
    flux31_generate = "blackforestlabs/flux-3.1/text-to-image",
    flux31_fast_generate = "blackforestlabs/flux-3.1/fast/text-to-image",
    flux3_generate = "blackforestlabs/flux-3/text-to-image",
    flux3klein_generate = "blackforestlabs/flux-3/klein/text-to-image",
    krea3_generate = "krea/v3/text-to-image",
    nanobananapro_generate = "fal-ai/nano-banana-pro",
    gptimage26_flare_generate = "openai/gpt-image-2.6/flare/text-to-image",
    gptimage26_sunburst_generate = "openai/gpt-image-2.6/sunburst/text-to-image",
    gptimage25_flare_generate = "openai/gpt-image-2.5/flare/text-to-image",
    gptimage25_sunburst_generate = "openai/gpt-image-2.5/sunburst/text-to-image",
    gptimage2_generate = "openai/gpt-image-2",
    qwen3_generate = "alibaba/qwen-image-3/text-to-image",
    mai27_generate = "microsoft/mai-image-2.7/text-to-image",
    mai27_flash_generate = "microsoft/mai-image-2.7/flash/text-to-image",
    ideogram_v46_generate = "ideogram/v4.6",
    ideogram_v4_generate = "ideogram/v4/instant",
    recraft_v41_flash_generate = "recraft/v4.1/flash/v2/text-to-image",
    recraft_v4_style_generate = "recraft/v4/style/text-to-image",
    recraft_v4_style_pro_generate = "recraft/v4/style/pro/text-to-image",
    krea2_style_generate = "fal-ai/krea-2/turbo/style",
    seedream55_generate = "bytedance/seedream/v5.5/text-to-image",
    seedream5lite_generate = "bytedance/seedream/v5/lite/text-to-image",
    seedream5_generate = "bytedance/seedream/v5/pro/text-to-image",
    grok2_generate = "xai/grok-imagine-image/v2.0/text-to-image",
    muse2_generate = "meta/muse-image-2",
    muse_generate = "meta/muse-image/text-to-image",
    fibo2_generate = "bria/fibo-2/generate",
    fibo15_generate = "bria/fibo-gen-1.5/text-to-image",
    minimax_h3_generate = "minimax/h3-image/text-to-image",
    kling4_generate = "kling/v4/text-to-image",
    nanobanana_lite_generate = "google/nano-banana-2-lite",
}

-- Last verified 2026-12-21 against fal's model pages. On that date the esrgan,
-- creative-upscaler, and aura-sr pages still reported `price: 0` for compute
-- seconds in page metadata, which reads as a display glitch rather than a free
-- model, so their previously published compute-second rates are kept. Sources:
-- https://fal.ai/models/<endpoint from FAL_ENDPOINTS>
-- Topaz and Bria Exact expose opaque "units" in billing metadata; use the model
-- pages' documented started-output-MP blocks instead. Nano Banana 3 Upsample is
-- token-billed. These are published rates, not job charges. Keep this snapshot
-- offline: opening an action must not need a key or a price lookup. Update the
-- date and all rates together when checking prices again.
local UPSCALE_PRICE_CHECKED_AT = "2026-12-21"
local UPSCALE_PRICES = {
    clarity = "$0.03/MP",
    crystal = "$0.016/MP",
    esrgan = "$0.00111/compute second; total depends on billed runtime",
    creative = "$0.00125/compute second; total depends on billed runtime",
    seedvr = "$0.001/MP; seamless endpoint $0.0025/MP",
    bria = "$0.04/image",
    bria_exact = "$0.08 per started 24 output MP (up to 24 MP: $0.08; 24-48 MP: $0.16; 48-72 MP: $0.24)",
    bria_creative = "$0.04/image",
    recraft_crisp = "$0.004/image",
    recraft_creative = "$0.25/image",
    nanobanana3_upsample = "Token-billed ($1.764/1M input tokens, $35.294/1M output image tokens); cost scales with resolution (2K/4K/8K)",
    topaz = "$0.08 per started 24 output MP (all Precision presets)",
    topaz_generative = "$0.08 per started 8 output MP for Wonder 3/3.5/4; $0.08 per started 4 output MP for all other listed presets",
    topaz_creative = "$0.08 per started 2 output MP",
    topaz_transparent = "$0.08 per started 24 output MP",
    aura_sr = "$0.0008/compute second; total depends on billed runtime",
}

local function with_upscale_price(model, description)
    return description .. " Last known fal.ai cost (USD; checked "
        .. UPSCALE_PRICE_CHECKED_AT .. "): " .. UPSCALE_PRICES[model]
        .. ". Published rate only; final billing may differ."
end

-- Escape a value for output: HTML metacharacters, and the shortcode brackets
-- with them, because this plugin's output goes back through the shortcode
-- processor. See mah.html_escape in plugin_system/manager.go.
local function html_escape(s)
    return s:gsub("&", "&amp;"):gsub("<", "&lt;"):gsub(">", "&gt;"):gsub('"', "&quot;"):gsub("'", "&#39;")
        :gsub("%[", "&#91;"):gsub("%]", "&#93;")
end

-- Supported raster image content types
local SUPPORTED_TYPES = {
    ["image/png"] = true,
    ["image/jpeg"] = true,
    ["image/webp"] = true,
    ["image/gif"] = true,
    ["image/tiff"] = true,
    ["image/bmp"] = true,
}

-- fal.ai retention controls — minimize how long fal.ai stores our I/O.
-- See https://fal.ai/docs/documentation/model-apis/media-expiration
--   X-Fal-Store-IO: 0  -> never store the JSON payload (default is 30 days)
--   X-Fal-Object-Lifecycle-Preference -> TTL for the generated output file
--     1 hour gives comfortable margin over RemoteResourceOverallTimeout (30m)
--     while keeping the output far shorter than the default (no expiration).
local function fal_request_headers(api_key)
    return {
        Authorization = "Key " .. api_key,
        ["Content-Type"] = "application/json",
        ["X-Fal-Store-IO"] = "0",
        ["X-Fal-Object-Lifecycle-Preference"] =
            '{"expiration_duration_seconds": 3600}',
    }
end

-- Apply a string param to payload only when present and non-empty.
local function apply_str(payload, key, val)
    if val ~= nil and val ~= "" then payload[key] = val end
end

-- Aspect ratio enum supported by image-apps-v2/photo-restoration. The model
-- always reshapes its output to one of these — `enhance_resolution=false`
-- does NOT preserve the source ratio (verified empirically: a 512×512 source
-- came back as 4096×3072 even with enhance_resolution=false). To keep the
-- restoration from changing aspect ratio, we always send the closest enum.
local ASPECT_ENUMS = {
    {ratio = "1:1",  value = 1.0},
    {ratio = "16:9", value = 16 / 9},
    {ratio = "9:16", value = 9 / 16},
    {ratio = "4:3",  value = 4 / 3},
    {ratio = "3:4",  value = 3 / 4},
}

-- Pick the aspect_ratio enum whose decimal ratio is closest to width/height.
-- Returns nil if dimensions are missing/invalid (caller should then omit the
-- aspect_ratio param and let the model use its own default).
local function pick_aspect_ratio(width, height)
    local w = tonumber(width)
    local h = tonumber(height)
    if not w or not h or w <= 0 or h <= 0 then return nil end
    local source = w / h
    local best, best_diff = nil, math.huge
    for _, e in ipairs(ASPECT_ENUMS) do
        local d = math.abs(source - e.value)
        if d < best_diff then
            best_diff = d
            best = e.ratio
        end
    end
    return best
end

-- Look up a resource's dimensions and return the closest aspect_ratio enum.
local function auto_aspect_ratio_for(resource_id)
    local info = mah.db.get_resource(resource_id)
    if not info then return nil end
    return pick_aspect_ratio(info.width, info.height)
end

-- Build a base64 data URI for a resource. Returns (data_uri, mime_type) or
-- raises an error via `error()` if the resource can't be loaded or is in an
-- unsupported format.
local function build_data_uri(resource_id)
    -- The reason is the third return value. It matters here: "file too large
    -- (max 52428800 bytes)" and "storage not available" are very different
    -- problems for whoever is looking at the failed job, and both used to
    -- surface as the same "Failed to read resource file data".
    local base64_data, mime_type, err = mah.db.get_resource_data(resource_id)
    if not base64_data then
        error("Failed to read resource file data for #" .. tostring(resource_id)
            .. (err and (": " .. err) or ""))
    end
    if not SUPPORTED_TYPES[mime_type] then
        error("Unsupported image format: " .. mime_type .. " for resource #" .. tostring(resource_id))
    end
    return "data:" .. mime_type .. ";base64," .. base64_data, mime_type
end

-- fal's CDN, where inputs are uploaded so a request can name them by URL.
-- fal documents it as the recommended way to pass files and data URIs as the
-- slow one: a data URI carries the whole file, a third larger, inside the
-- queue request itself. Both hosts are inside `network`: rest.fal.ai under
-- *.fal.ai, v3.fal.media under *.fal.media.
-- See https://fal.ai/docs/documentation/model-apis/fal-cdn
local FAL_CDN_TOKEN_URL = "https://rest.fal.ai/storage/auth/token?storage_type=fal-cdn-v3"
local FAL_CDN_UPLOAD_URL = "https://v3.fal.media/files/upload"
local FAL_INPUT_LIFECYCLE = '{"expiration_duration_seconds": 3600}'

-- Ask fal for a short-lived CDN upload token. Returns {header, upload_url} or
-- (nil, reason). The token's own base URL is used only when it is a fal.media
-- host, so an odd answer cannot aim the upload anywhere else.
local function fal_cdn_token(api_key)
    local resp = mah.http.post_sync(FAL_CDN_TOKEN_URL, "{}", {
        headers = {Authorization = "Key " .. api_key, ["Content-Type"] = "application/json"},
        timeout = 15,
    })
    if resp.error then return nil, resp.error end
    if resp.status_code ~= 200 and resp.status_code ~= 201 then
        return nil, "token status " .. tostring(resp.status_code)
    end
    local t = mah.json.decode(resp.body or "")
    if not t or type(t.token) ~= "string" or t.token == "" then
        return nil, "token response has no token"
    end
    local upload_url = FAL_CDN_UPLOAD_URL
    if type(t.base_url) == "string" and t.base_url:match("^https://[%w%-]+%.fal%.media/?$") then
        upload_url = (t.base_url:gsub("/$", "")) .. "/files/upload"
    end
    local token_type = type(t.token_type) == "string" and t.token_type ~= "" and t.token_type or "Bearer"
    return {header = token_type .. " " .. t.token, upload_url = upload_url}
end

-- Upload one base64 data URI's bytes to fal's CDN. Returns its URL or
-- (nil, reason).
local function fal_cdn_upload(cdn, data_uri, file_name)
    -- Matching the full base64 payload exceeds gopher-lua's pattern limit on
    -- large images. Split literally and match only the short data URI header.
    local comma = data_uri:find(",", 1, true)
    local mime = comma and data_uri:sub(1, comma - 1):match("^data:([^;,]+);base64$")
    if not mime then return nil, "not a base64 data URI" end
    local b64 = data_uri:sub(comma + 1)
    local bytes, decode_err = mah.util.base64.decode(b64)
    if not bytes then return nil, decode_err end
    local resp = mah.http.post_sync(cdn.upload_url, bytes, {
        headers = {
            Authorization = cdn.header,
            ["Content-Type"] = mime,
            ["X-Fal-File-Name"] = file_name,
            ["X-Fal-Object-Lifecycle"] = FAL_INPUT_LIFECYCLE,
            ["X-Fal-Object-Lifecycle-Preference"] = FAL_INPUT_LIFECYCLE,
        },
        timeout = 60,
    })
    if resp.error then return nil, resp.error end
    if resp.status_code ~= 200 and resp.status_code ~= 201 then
        return nil, "upload status " .. tostring(resp.status_code) .. ": " .. (resp.body or ""):sub(1, 200)
    end
    local r = mah.json.decode(resp.body or "")
    if not r or type(r.access_url) ~= "string" or not r.access_url:match("^https://") then
        return nil, "upload response has no access_url"
    end
    return r.access_url
end

local MIME_EXTENSIONS = {
    ["image/jpeg"] = "jpg", ["image/png"] = "png", ["image/webp"] = "webp",
    ["image/gif"] = "gif", ["image/tiff"] = "tiff", ["image/bmp"] = "bmp",
}

-- Replace each data URI in `uris` (in place) with a fal CDN URL, uploading
-- each distinct one once. Any failure leaves every URI as it was: the data
-- URI is slower, not wrong, so a CDN problem must not fail the job.
local function upload_inputs(uris, api_key)
    local cdn, token_err = fal_cdn_token(api_key)
    if not cdn then
        mah.log("warn", "[fal.ai] cdn upload: no token (" .. tostring(token_err) .. "), sending images inline")
        return false
    end
    local uploaded, urls = {}, {}
    for i, uri in ipairs(uris) do
        local url = uploaded[uri]
        if not url then
            local mime = uri:match("^data:([^;,]+);") or ""
            local name = "input-" .. i .. "." .. (MIME_EXTENSIONS[mime] or "bin")
            local err
            url, err = fal_cdn_upload(cdn, uri, name)
            if not url then
                mah.log("warn", "[fal.ai] cdn upload failed (" .. tostring(err) .. "), sending images inline")
                return false
            end
            uploaded[uri] = url
        end
        urls[i] = url
    end
    for i, url in ipairs(urls) do uris[i] = url end
    return true
end

-- Apply a numeric param to payload only when it parses as a number.
local function apply_num(payload, key, val)
    local n = tonumber(val)
    if n then payload[key] = n end
end

-- Apply a boolean param to payload, accepting both bools and "true"/"false" strings.
local function apply_bool(payload, key, val)
    if val ~= nil then payload[key] = (val == "true" or val == true) end
end

-- The image_urls list every multi-image edit model takes. The extra_images picker
-- defaults to the trigger resource, so it normally already contains the source;
-- when it was cleared, fall back to the source alone.
local function edit_image_urls(data_uri, extra_data_uris)
    local urls = extra_data_uris or {}
    if #urls == 0 then
        return {data_uri}
    end
    return urls
end

-- Build API request payload based on action and options.
-- resource_id is used by actions that need to look up source-image properties
-- (e.g. restore auto-detects the aspect_ratio from the source's dimensions).
local function build_request(action_id, data_uri, params, resource_id, extra_data_uris)
    if action_id == "colorize" then
        local model = params.model or "ddcolor"
        if model == "topaz_colorize" then
            local payload = {image_url = data_uri, model = "Colorize"}
            apply_str(payload, "output_format", params.topaz_colorize_output_format)
            mah.log("info", "[fal.ai] build_request: action=colorize, endpoint=" .. FAL_ENDPOINTS.topaz_adjust)
            return FAL_ENDPOINTS.topaz_adjust, payload
        end
        mah.log("info", "[fal.ai] build_request: action=colorize, endpoint=" .. FAL_ENDPOINTS.colorize)
        return FAL_ENDPOINTS.colorize, {image_url = data_uri}

    elseif action_id == "adjust" then
        local model = params.model or "adjust_v2"
        local payload = {
            image_url = data_uri,
            model = model == "white_balance" and "White Balance" or "Adjust V2",
        }
        apply_str(payload, "output_format", params.output_format)
        mah.log("info", "[fal.ai] build_request: action=adjust, model=" .. payload.model)
        return FAL_ENDPOINTS.topaz_adjust, payload

    elseif action_id == "upscale" then
        local model = params.model or "clarity"
        mah.log("info", "[fal.ai] build_request: action=upscale, model=" .. model)

        if model == "esrgan" then
            -- ESRGAN: scale and model variant (current default scale=4 preserves prior behavior)
            local payload = {image_url = data_uri}
            apply_str(payload, "model", params.esrgan_model)
            apply_num(payload, "scale", params.esrgan_scale)
            apply_bool(payload, "face", params.esrgan_face)
            apply_str(payload, "output_format", params.esrgan_output_format)
            mah.log("info", "[fal.ai] build_request: using ESRGAN, scale=" .. tostring(payload.scale) .. ", model=" .. tostring(payload.model))
            return FAL_ENDPOINTS.esrgan, payload

        elseif model == "creative" then
            local payload = {image_url = data_uri}
            apply_str(payload, "prompt", params.creative_prompt)
            apply_num(payload, "scale", params.creative_scale)
            apply_num(payload, "creativity", params.creative_creativity)
            apply_num(payload, "detail", params.creative_detail)
            apply_num(payload, "shape_preservation", params.creative_shape_preservation)
            mah.log("info", "[fal.ai] build_request: using Creative Upscaler, scale=" .. tostring(payload.scale))
            return FAL_ENDPOINTS.creative, payload

        elseif model == "crystal" then
            -- Crystal uses a uniform scale factor. Low creativity constrains
            -- reconstruction but cannot guarantee identical facial details.
            local payload = {image_url = data_uri}
            apply_num(payload, "creativity", params.crystal_creativity)
            apply_num(payload, "scale_factor", params.crystal_scale_factor)
            apply_str(payload, "output_format", params.crystal_output_format)
            mah.log("info", "[fal.ai] build_request: using Crystal Upscaler, scale=" .. tostring(payload.scale_factor) .. ", creativity=" .. tostring(payload.creativity))
            return FAL_ENDPOINTS.crystal, payload

        elseif model == "seedvr" then
            -- The `seamless` sibling endpoint tiles without visible seams and takes
            -- the same input schema with one exception: its output_format enum
            -- spells JPEG "jpeg", where the plain endpoint — and this action's
            -- default — says "jpg". Sending "jpg" there is a 422.
            local seamless = (params.seedvr_seamless == "true" or params.seedvr_seamless == true)
            local endpoint = seamless and FAL_ENDPOINTS.seedvr_seamless or FAL_ENDPOINTS.seedvr
            local payload = {image_url = data_uri}
            apply_str(payload, "upscale_mode", params.seedvr_upscale_mode)
            apply_num(payload, "upscale_factor", params.seedvr_upscale_factor)
            apply_str(payload, "target_resolution", params.seedvr_target_resolution)
            apply_num(payload, "noise_scale", params.seedvr_noise_scale)
            apply_str(payload, "output_format", params.seedvr_output_format)
            if seamless and payload.output_format == "jpg" then
                payload.output_format = "jpeg"
            end
            mah.log("info", "[fal.ai] build_request: using SeedVR Upscaler, mode=" .. tostring(payload.upscale_mode) .. ", seamless=" .. tostring(seamless))
            return endpoint, payload

        elseif model == "bria" then
            local payload = {image_url = data_uri}
            apply_num(payload, "desired_increase", params.bria_desired_increase)
            apply_str(payload, "output_type", params.bria_output_type)
            apply_bool(payload, "preserve_alpha", params.bria_precision_preserve_alpha)
            apply_bool(payload, "preserve_color", params.bria_preserve_color)
            return FAL_ENDPOINTS.bria, payload

        elseif model == "bria_exact" then
            local payload = {image_url = data_uri}
            apply_num(payload, "upscale_factor", params.bria_exact_upscale_factor)
            apply_num(payload, "input_sharpness", params.bria_exact_input_sharpness)
            apply_bool(payload, "preserve_alpha", params.bria_exact_preserve_alpha)
            if params.bria_exact_output_format ~= "auto" then
                apply_str(payload, "output_format", params.bria_exact_output_format)
            end
            apply_num(payload, "seed", params.bria_exact_seed)
            mah.log("info", "[fal.ai] build_request: using Bria Upscale Exact, factor=" .. tostring(payload.upscale_factor))
            return FAL_ENDPOINTS.bria_exact, payload

        elseif model == "nanobanana3_upsample" then
            local payload = {image_urls = {data_uri}}
            apply_str(payload, "resolution", params.nanobanana3_upsample_resolution)
            apply_str(payload, "output_format", params.nanobanana3_upsample_output_format)
            apply_str(payload, "safety_tolerance", params.nanobanana3_upsample_safety_tolerance)
            mah.log("info", "[fal.ai] build_request: using Nano Banana 3 Upsample, resolution=" .. tostring(payload.resolution))
            return FAL_ENDPOINTS.nanobanana3_upsample, payload

        elseif model == "recraft_crisp" or model == "recraft_creative" then
            -- Both schemas accept a PNG image, with no prompt or scale control.
            return FAL_ENDPOINTS[model], {image_url = data_uri}

        elseif model == "bria_creative" then
            local payload = {image_url = data_uri}
            apply_bool(payload, "preserve_alpha", params.bria_preserve_alpha)
            mah.log("info", "[fal.ai] build_request: using Bria Creative Upscaler")
            return FAL_ENDPOINTS.bria_creative, payload

        elseif model == "topaz" then
            -- Topaz split its image upscaler into task-specific endpoints in
            -- August 2026. `topaz` now means the faithful Precision family.
            local payload = {image_url = data_uri}
            apply_str(payload, "model", params.topaz_model)
            apply_num(payload, "upscale_factor", params.topaz_upscale_factor)
            apply_str(payload, "subject_detection", params.topaz_subject_detection)
            apply_bool(payload, "face_enhancement", params.topaz_face_enhancement)
            apply_num(payload, "face_enhancement_strength", params.topaz_face_enhancement_strength)
            apply_num(payload, "face_enhancement_creativity", params.topaz_face_enhancement_creativity)
            apply_num(payload, "fix_compression", params.topaz_fix_compression)
            apply_num(payload, "denoise", params.topaz_denoise)
            apply_num(payload, "sharpen", params.topaz_sharpen)
            apply_num(payload, "strength", params.topaz_text_refine_strength)
            apply_str(payload, "output_format", params.topaz_output_format)
            mah.log("info", "[fal.ai] build_request: using Topaz Precision, model=" .. tostring(payload.model) .. ", factor=" .. tostring(payload.upscale_factor))
            return FAL_ENDPOINTS.topaz_precision, payload

        elseif model == "topaz_generative" then
            local payload = {image_url = data_uri}
            apply_str(payload, "model", params.topaz_generative_model)
            apply_num(payload, "upscale_factor", params.topaz_generative_upscale_factor)
            apply_str(payload, "subject_detection", params.topaz_generative_subject_detection)
            apply_bool(payload, "face_enhancement", params.topaz_generative_face_enhancement)
            apply_num(payload, "face_enhancement_strength", params.topaz_generative_face_strength)
            apply_num(payload, "face_enhancement_creativity", params.topaz_generative_face_creativity)
            apply_str(payload, "prompt", params.topaz_generative_prompt)
            apply_bool(payload, "autoprompt", params.topaz_generative_autoprompt)
            apply_num(payload, "creativity", params.topaz_generative_creativity)
            apply_num(payload, "texture", params.topaz_generative_texture)
            apply_num(payload, "detail", params.topaz_generative_detail)
            if params.topaz_generative_enhancement_strength ~= "auto" then
                apply_str(payload, "enhancement_strength", params.topaz_generative_enhancement_strength)
            end
            apply_num(payload, "denoise", params.topaz_generative_denoise)
            apply_num(payload, "sharpen", params.topaz_generative_sharpen)
            apply_str(payload, "output_format", params.topaz_generative_output_format)
            mah.log("info", "[fal.ai] build_request: using Topaz Generative, model=" .. tostring(payload.model))
            return FAL_ENDPOINTS.topaz_generative, payload

        elseif model == "topaz_creative" then
            local payload = {image_url = data_uri}
            apply_str(payload, "model", params.topaz_creative_model)
            apply_num(payload, "upscale_factor", params.topaz_creative_upscale_factor)
            apply_bool(payload, "autoprompt", params.topaz_creative_autoprompt)
            apply_bool(payload, "color_preservation", params.topaz_creative_color_preservation)
            apply_num(payload, "creativity", params.topaz_creative_creativity)
            apply_str(payload, "output_format", params.topaz_creative_output_format)
            mah.log("info", "[fal.ai] build_request: using Topaz Creative, model=" .. tostring(payload.model))
            return FAL_ENDPOINTS.topaz_creative, payload

        elseif model == "topaz_transparent" then
            mah.log("info", "[fal.ai] build_request: using Topaz Transparent (fixed 4x PNG)")
            return FAL_ENDPOINTS.topaz_transparent, {image_url = data_uri, output_format = "png"}

        elseif model == "aura_sr" then
            -- Aura SR: tile-based 4x GAN. The v2 checkpoint handles JPEG-degraded
            -- inputs noticeably better than v1.
            local payload = {image_url = data_uri}
            apply_num(payload, "upscale_factor", params.aura_sr_upscale_factor)
            apply_bool(payload, "overlapping_tiles", params.aura_sr_overlapping_tiles)
            apply_str(payload, "checkpoint", params.aura_sr_checkpoint)
            mah.log("info", "[fal.ai] build_request: using Aura SR, checkpoint=" .. tostring(payload.checkpoint))
            return FAL_ENDPOINTS.aura_sr, payload

        else
            -- Clarity (default). Safety checker stays off; existing prompt defaults preserved via param defaults.
            local payload = {image_url = data_uri, enable_safety_checker = false}
            apply_str(payload, "prompt", params.clarity_prompt)
            apply_str(payload, "negative_prompt", params.clarity_negative_prompt)
            apply_num(payload, "upscale_factor", params.clarity_upscale_factor)
            apply_num(payload, "creativity", params.clarity_creativity)
            apply_num(payload, "resemblance", params.clarity_resemblance)
            apply_num(payload, "guidance_scale", params.clarity_guidance_scale)
            apply_num(payload, "num_inference_steps", params.clarity_num_inference_steps)
            mah.log("info", "[fal.ai] build_request: using Clarity Upscaler")
            return FAL_ENDPOINTS.clarity, payload
        end

    elseif action_id == "restore" then
        local model = params.model or "photo_restoration"
        mah.log("info", "[fal.ai] build_request: action=restore, model=" .. model)

        if model == "codeformer" then
            -- Face-focused restoration. Output dims = input × upscale_factor;
            -- aspect ratio is preserved by the model (no width/height/aspect
            -- params in the schema).
            local payload = {image_url = data_uri}
            apply_num(payload, "fidelity", params.codeformer_fidelity)
            apply_num(payload, "upscale_factor", params.codeformer_upscale_factor)
            apply_bool(payload, "face_upscale", params.codeformer_face_upscale)
            apply_bool(payload, "aligned", params.codeformer_aligned)
            apply_bool(payload, "only_center_face", params.codeformer_only_center_face)
            mah.log("info", "[fal.ai] build_request: codeformer fidelity=" .. tostring(payload.fidelity) .. ", upscale_factor=" .. tostring(payload.upscale_factor) .. ", face_upscale=" .. tostring(payload.face_upscale))
            return FAL_ENDPOINTS.codeformer, payload

        elseif model == "nafnet_denoise" then
            -- NAFNet denoise: fal explicitly markets this for ISO noise and
            -- compression artifacts (JPEG blockiness, ringing, banding). Pure
            -- restoration — no upscale, preserves resolution + aspect ratio.
            local payload = {image_url = data_uri}
            apply_num(payload, "seed", params.nafnet_seed)
            mah.log("info", "[fal.ai] build_request: nafnet/denoise")
            return FAL_ENDPOINTS.nafnet_denoise, payload

        elseif model == "nafnet_deblur" then
            -- NAFNet deblur: companion to denoise — fixes camera shake / motion
            -- blur. No upscale, preserves resolution + aspect ratio.
            local payload = {image_url = data_uri}
            apply_num(payload, "seed", params.nafnet_seed)
            mah.log("info", "[fal.ai] build_request: nafnet/deblur")
            return FAL_ENDPOINTS.nafnet_deblur, payload

        elseif model == "topaz_restore" then
            local payload = {image_url = data_uri}
            apply_str(payload, "model", params.topaz_restore_model)
            apply_str(payload, "output_format", params.topaz_restore_output_format)
            mah.log("info", "[fal.ai] build_request: Topaz Restore model=" .. tostring(payload.model))
            return FAL_ENDPOINTS.topaz_restore, payload

        elseif model == "topaz_denoise" then
            local payload = {image_url = data_uri}
            apply_str(payload, "model", params.topaz_denoise_model)
            apply_str(payload, "output_format", params.topaz_denoise_output_format)
            mah.log("info", "[fal.ai] build_request: Topaz Denoise model=" .. tostring(payload.model))
            return FAL_ENDPOINTS.topaz_denoise, payload
        end

        -- photo_restoration (image-apps-v2): default. Always 4K-reshapes; we
        -- compensate by auto-picking the aspect_ratio enum closest to the
        -- source's actual dimensions when the user hasn't overridden.
        local payload = {
            image_url = data_uri,
            enable_safety_checker = false,
        }
        apply_bool(payload, "fix_colors", params.fix_colors)
        apply_bool(payload, "remove_scratches", params.remove_scratches)
        apply_bool(payload, "enhance_resolution", params.enhance_resolution)
        local ratio = params.aspect_ratio
        local resolved_via = "user"
        if ratio == nil or ratio == "" or ratio == "auto" then
            ratio = resource_id and auto_aspect_ratio_for(resource_id) or nil
            resolved_via = "auto"
        end
        if ratio ~= nil and ratio ~= "" then
            payload.aspect_ratio = { ratio = ratio }
        end
        mah.log("info", "[fal.ai] build_request: photo_restoration fix_colors=" .. tostring(payload.fix_colors) .. ", remove_scratches=" .. tostring(payload.remove_scratches) .. ", enhance_resolution=" .. tostring(payload.enhance_resolution) .. ", aspect_ratio=" .. tostring(ratio) .. " (" .. resolved_via .. ")")
        return FAL_ENDPOINTS.restore, payload

    elseif action_id == "edit" then
        local model = params.model or "flux31_fast"
        local prompt = params.prompt or ""
        mah.log("info", "[fal.ai] build_request: action=edit, model=" .. model .. ", prompt=" .. prompt:sub(1, 100))

        if model == "nanobanana3" then
            -- Nano Banana 3 Edit: up to 14 references, 1K-8K output, background
            -- transparency, optional mask, thinking, web & image search.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 14 then
                error("Nano Banana 3 accepts at most 14 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "aspect_ratio", params.nanobanana3_aspect_ratio)
            apply_str(payload, "resolution", params.nanobanana3_resolution)
            apply_str(payload, "background", params.nanobanana3_background)
            apply_str(payload, "output_format", params.nanobanana3_output_format)
            if payload.background == "transparent" and payload.output_format == "jpeg" then
                payload.output_format = "png"
            end
            apply_str(payload, "safety_tolerance", params.nanobanana3_safety_tolerance)
            apply_num(payload, "seed", params.nanobanana3_seed)
            apply_str(payload, "thinking_level", params.nanobanana3_thinking_level)
            apply_str(payload, "system_prompt", params.nanobanana3_system_prompt)
            apply_str(payload, "mask_url", params.nanobanana3_mask_url)
            apply_bool(payload, "enable_web_search", params.nanobanana3_enable_web_search)
            apply_bool(payload, "enable_image_search", params.nanobanana3_enable_image_search)
            apply_bool(payload, "limit_generations", params.nanobanana3_limit_generations)
            mah.log("info", "[fal.ai] build_request: Nano Banana 3 edit mode, image_count=" .. #image_urls .. ", aspect=" .. tostring(payload.aspect_ratio) .. ", res=" .. tostring(payload.resolution))
            return FAL_ENDPOINTS.nanobanana3, payload

        elseif model == "flux31" or model == "flux31_fast" then
            -- FLUX 3.1 / Fast Edit: up to 10 references, 1k/2k/4k resolution,
            -- integer 0-4 safety tolerance, optional prompt expansion, no seed.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 10 then
                error("FLUX 3.1 accepts at most 10 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, prompt = prompt}
            apply_str(payload, "aspect_ratio", params.flux31_aspect_ratio)
            apply_str(payload, "resolution", params.flux31_resolution)
            apply_bool(payload, "enable_prompt_expansion", params.flux31_enable_prompt_expansion)
            apply_num(payload, "safety_tolerance", params.flux31_safety_tolerance)
            apply_str(payload, "output_format", params.flux31_output_format)
            mah.log("info", "[fal.ai] build_request: " .. model .. " edit mode, image_count=" .. #image_urls .. ", aspect=" .. tostring(payload.aspect_ratio) .. ", res=" .. tostring(payload.resolution))
            return FAL_ENDPOINTS[model], payload

        elseif model == "gptimage26_flare" or model == "gptimage26_sunburst" then
            -- GPT Image 2.6 Flare / Sunburst: up to 16 references, mask, six
            -- quality tiers, independent reasoning_effort, transparency, safety
            -- checker, and JPEG/WebP compression.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 16 then
                error("GPT Image 2.6 accepts at most 16 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "mask_url", params.gptimage26_mask_url)
            apply_str(payload, "image_size", params.gptimage26_image_size)
            apply_str(payload, "quality", params.gptimage26_quality)
            apply_str(payload, "reasoning_effort", params.gptimage26_reasoning_effort)
            apply_str(payload, "background", params.gptimage26_background)
            apply_str(payload, "output_format", params.gptimage26_output_format)
            if payload.background == "transparent" and payload.output_format == "jpeg" then
                payload.output_format = "png"
            end
            if payload.output_format == "jpeg" or payload.output_format == "webp" then
                apply_num(payload, "output_compression", params.gptimage26_output_compression)
            end
            apply_bool(payload, "enable_safety_checker", params.gptimage26_enable_safety_checker)
            mah.log("info", "[fal.ai] build_request: " .. model .. " edit mode, image_count=" .. #image_urls .. ", quality=" .. tostring(payload.quality) .. ", reasoning=" .. tostring(payload.reasoning_effort))
            return FAL_ENDPOINTS[model], payload

        elseif model == "seedream55" then
            -- Seedream 5.5 Edit: up to 10 references, auto_1K/1.5K/2K or fixed
            -- sizes, background transparency (forces PNG), boolean safety checker.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 10 then
                error("Seedream 5.5 accepts at most 10 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
                watermark = false,
            }
            apply_str(payload, "image_size", params.seedream55_image_size)
            apply_str(payload, "background", params.seedream55_background)
            apply_str(payload, "output_format", params.seedream55_output_format)
            if payload.background == "transparent" and payload.output_format == "jpeg" then
                payload.output_format = "png"
            end
            apply_bool(payload, "enable_safety_checker", params.seedream55_enable_safety_checker)
            mah.log("info", "[fal.ai] build_request: Seedream 5.5 edit mode, image_count=" .. #image_urls .. ", size=" .. tostring(payload.image_size))
            return FAL_ENDPOINTS.seedream55, payload

        elseif model == "muse2" then
            -- Meta Muse Image 2 Edit: up to 10 references, custom aspect ratio,
            -- JPEG/PNG/WebP output.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 10 then
                error("Muse Image 2 accepts at most 10 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            if params.muse2_aspect_ratio ~= "auto" then
                apply_str(payload, "aspect_ratio", params.muse2_aspect_ratio)
            end
            apply_str(payload, "output_format", params.muse2_output_format)
            mah.log("info", "[fal.ai] build_request: Muse Image 2 edit mode, image_count=" .. #image_urls)
            return FAL_ENDPOINTS.muse2, payload

        elseif model == "ideogram_v46" then
            -- Ideogram 4.6 Edit takes one primary `image_url` plus up to 4
            -- `reference_image_urls` (3 when a mask is provided).
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local has_mask = params.ideogram_v46_mask_url ~= nil and params.ideogram_v46_mask_url ~= ""
            local max_total = has_mask and 4 or 5
            if #image_urls > max_total then
                error("Ideogram 4.6 Edit accepts at most " .. max_total .. " input images"
                    .. (has_mask and " when a mask is set" or "")
                    .. ", but " .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_url = image_urls[1],
                prompt = prompt,
            }
            if #image_urls > 1 then
                local refs = {}
                for i = 2, #image_urls do refs[#refs + 1] = image_urls[i] end
                payload.reference_image_urls = refs
            end
            apply_str(payload, "edit_precision", params.ideogram_v46_edit_precision)
            apply_str(payload, "quality", params.ideogram_v46_quality)
            apply_str(payload, "mask_url", params.ideogram_v46_mask_url)
            if payload.edit_precision ~= "high" then
                if not has_mask then
                    apply_str(payload, "image_size", params.ideogram_v46_image_size)
                end
                if params.ideogram_v46_background ~= "auto" then
                    apply_str(payload, "background", params.ideogram_v46_background)
                end
            end
            apply_num(payload, "seed", params.ideogram_v46_seed)
            apply_bool(payload, "enable_safety_checker", params.ideogram_v46_enable_safety_checker)
            mah.log("info", "[fal.ai] build_request: Ideogram 4.6 edit mode, image_count=" .. #image_urls .. ", precision=" .. tostring(payload.edit_precision))
            return FAL_ENDPOINTS.ideogram_v46, payload

        elseif model == "mai27" or model == "mai27_flash" then
            -- Microsoft MAI-Image-2.7 / Flash Edit: up to 5 references, 1K/2K
            -- resolution, optional preset image_size, opaque/transparent bg.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 5 then
                error("MAI-Image-2.7 accepts at most 5 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            if params.mai27_image_size ~= "auto" then
                apply_str(payload, "image_size", params.mai27_image_size)
            end
            apply_str(payload, "resolution", params.mai27_resolution)
            apply_str(payload, "background", params.mai27_background)
            apply_str(payload, "output_format", params.mai27_output_format)
            if payload.background == "transparent" and payload.output_format == "jpeg" then
                payload.output_format = "png"
            end
            mah.log("info", "[fal.ai] build_request: " .. model .. " edit mode, image_count=" .. #image_urls .. ", res=" .. tostring(payload.resolution))
            return FAL_ENDPOINTS[model], payload

        elseif model == "fibo2" then
            -- Bria Fibo 2.0 Edit: 1-4 references, free-form `instruction`,
            -- optional mask, optional aspect ratio, deterministic seed.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 4 then
                error("Bria Fibo 2.0 accepts at most 4 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, instruction = prompt}
            if params.fibo2_aspect_ratio ~= "auto" then
                apply_str(payload, "aspect_ratio", params.fibo2_aspect_ratio)
            end
            apply_str(payload, "mask_url", params.fibo2_mask_url)
            apply_num(payload, "seed", params.fibo2_seed)
            mah.log("info", "[fal.ai] build_request: Bria Fibo 2.0 edit mode, image_count=" .. #image_urls)
            return FAL_ENDPOINTS.fibo2, payload

        elseif model == "minimax_h3" then
            -- MiniMax H3 Image Edit: up to 16 references, preset or auto size,
            -- JPEG/PNG/WebP output.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 16 then
                error("MiniMax H3 Image accepts at most 16 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, prompt = prompt, num_images = 1}
            apply_str(payload, "image_size", params.minimax_h3_image_size)
            apply_str(payload, "output_format", params.minimax_h3_output_format)
            mah.log("info", "[fal.ai] build_request: MiniMax H3 edit mode, image_count=" .. #image_urls)
            return FAL_ENDPOINTS.minimax_h3, payload

        elseif model == "kling4" then
            -- Kling Image V4 Image-to-Image: reference images, 2K/4K/8K, single
            -- image output.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
                result_type = "single",
                num_images = 1,
            }
            apply_str(payload, "aspect_ratio", params.kling4_aspect_ratio)
            apply_str(payload, "resolution", params.kling4_resolution)
            mah.log("info", "[fal.ai] build_request: Kling Image V4 edit mode, image_count=" .. #image_urls .. ", res=" .. tostring(payload.resolution))
            return FAL_ENDPOINTS.kling4, payload

        elseif model == "flux1dev" then
            -- flux1dev takes a single image_url, supports strength / steps / guidance / acceleration.
            -- BaseImageToInput has no safety_tolerance field — the schema-side switch is enable_safety_checker.
            local payload = {
                image_url = data_uri,
                prompt = prompt,
                strength = tonumber(params.strength) or 0.95,
                num_inference_steps = 40,
                guidance_scale = 3.5,
            }
            apply_num(payload, "num_inference_steps", params.flux1dev_num_inference_steps)
            apply_num(payload, "guidance_scale", params.flux1dev_guidance_scale)
            apply_str(payload, "acceleration", params.flux1dev_acceleration)
            apply_num(payload, "seed", params.flux1dev_seed)
            apply_bool(payload, "enable_safety_checker", params.flux1dev_enable_safety_checker)
            apply_str(payload, "output_format", params.flux1dev_output_format)
            mah.log("info", "[fal.ai] build_request: flux1dev strength=" .. tostring(payload.strength) .. ", steps=" .. tostring(payload.num_inference_steps) .. ", guidance=" .. tostring(payload.guidance_scale) .. ", accel=" .. tostring(payload.acceleration))
            return FAL_ENDPOINTS.flux1dev, payload

        elseif model == "nanobanana2" then
            -- NanoBanana2ImageToImageInput.safety_tolerance is a string enum '1'..'6', not a number.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "aspect_ratio", params.nanobanana2_aspect_ratio)
            apply_str(payload, "resolution", params.nanobanana2_resolution)
            apply_str(payload, "output_format", params.nanobanana2_output_format)
            apply_str(payload, "safety_tolerance", params.nanobanana2_safety_tolerance)
            apply_num(payload, "seed", params.nanobanana2_seed)
            if params.nanobanana2_thinking_level ~= "off" then
                apply_str(payload, "thinking_level", params.nanobanana2_thinking_level)
            end
            apply_str(payload, "system_prompt", params.nanobanana2_system_prompt)
            apply_bool(payload, "enable_web_search", params.nanobanana2_enable_web_search)
            apply_bool(payload, "limit_generations", params.nanobanana2_limit_generations)
            mah.log("info", "[fal.ai] build_request: nanobanana2 edit mode, image_count=" .. #image_urls .. ", aspect=" .. tostring(payload.aspect_ratio) .. ", res=" .. tostring(payload.resolution) .. ", safety=" .. tostring(payload.safety_tolerance))
            return FAL_ENDPOINTS.nanobanana2, payload

        elseif model == "nanobananapro" then
            -- NanoBananaProEditInput: same family as nanobanana2, but its
            -- aspect_ratio enum drops the extreme 4:1/1:4/8:1/1:8 panoramas and
            -- its resolution enum has no 0.5K.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "aspect_ratio", params.nanobananapro_aspect_ratio)
            apply_str(payload, "resolution", params.nanobananapro_resolution)
            apply_str(payload, "output_format", params.nanobananapro_output_format)
            apply_str(payload, "safety_tolerance", params.nanobananapro_safety_tolerance)
            apply_num(payload, "seed", params.nanobananapro_seed)
            apply_str(payload, "system_prompt", params.nanobananapro_system_prompt)
            apply_bool(payload, "enable_web_search", params.nanobananapro_enable_web_search)
            apply_bool(payload, "limit_generations", params.nanobananapro_limit_generations)
            mah.log("info", "[fal.ai] build_request: nanobananapro edit mode, image_count=" .. #image_urls .. ", aspect=" .. tostring(payload.aspect_ratio) .. ", res=" .. tostring(payload.resolution) .. ", safety=" .. tostring(payload.safety_tolerance))
            return FAL_ENDPOINTS.nanobananapro, payload

        elseif model == "gptimage25_flare" or model == "gptimage25_sunburst" then
            -- GPT Image 2.5 Flare and Sunburst share the same edit schema:
            -- prompt + up to 16 images, with mask, quality, background, and
            -- output-compression controls.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 16 then
                error("GPT Image 2.5 accepts at most 16 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "mask_url", params.gptimage25_mask_url)
            apply_str(payload, "image_size", params.gptimage25_image_size)
            apply_str(payload, "quality", params.gptimage25_quality)
            apply_str(payload, "background", params.gptimage25_background)
            apply_str(payload, "output_format", params.gptimage25_output_format)
            if payload.background == "transparent" and payload.output_format == "jpeg" then
                payload.output_format = "png"
            end
            if payload.output_format == "jpeg" or payload.output_format == "webp" then
                apply_num(payload, "output_compression", params.gptimage25_output_compression)
            end
            mah.log("info", "[fal.ai] build_request: " .. model .. " edit mode, image_count=" .. #image_urls .. ", size=" .. tostring(payload.image_size) .. ", quality=" .. tostring(payload.quality))
            return FAL_ENDPOINTS[model], payload

        elseif model == "qwen3" then
            -- Qwen Image 3 accepts 1-3 reference images and uses an explicit
            -- prompt-expansion and safety-checker switch.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 3 then
                error("Qwen Image 3 accepts at most 3 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            if params.qwen3_negative_prompt and #params.qwen3_negative_prompt > 500 then
                error("Qwen Image 3 negative prompts are limited to 500 characters.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "negative_prompt", params.qwen3_negative_prompt)
            apply_str(payload, "image_size", params.qwen3_image_size)
            apply_bool(payload, "enable_prompt_expansion", params.qwen3_enable_prompt_expansion)
            apply_num(payload, "seed", params.qwen3_seed)
            apply_bool(payload, "enable_safety_checker", params.qwen3_enable_safety_checker)
            apply_str(payload, "output_format", params.qwen3_output_format)
            mah.log("info", "[fal.ai] build_request: Qwen Image 3 edit mode, image_count=" .. #image_urls)
            return FAL_ENDPOINTS.qwen3, payload

        elseif model == "ideogram_v4" then
            -- Ideogram V4 image-to-image uses one source image and exposes
            -- rendering speed, prompt expansion, strength, and safety controls.
            local payload = {
                image_url = data_uri,
                prompt = prompt,
            }
            apply_str(payload, "expansion_model", params.ideogram_v4_expansion_model)
            apply_str(payload, "image_size", params.ideogram_v4_image_size)
            apply_str(payload, "rendering_speed", params.ideogram_v4_rendering_speed)
            apply_str(payload, "acceleration", params.ideogram_v4_acceleration)
            apply_num(payload, "strength", params.ideogram_v4_strength)
            apply_num(payload, "seed", params.ideogram_v4_seed)
            apply_bool(payload, "enable_safety_checker", params.ideogram_v4_enable_safety_checker)
            apply_str(payload, "output_format", params.ideogram_v4_output_format)
            mah.log("info", "[fal.ai] build_request: Ideogram V4 edit mode, size=" .. tostring(payload.image_size) .. ", strength=" .. tostring(payload.strength))
            return FAL_ENDPOINTS.ideogram_v4, payload

        elseif model == "seedream5lite" then
            -- Seedream 5.0 Lite supports up to 10 references, automatic 2K/3K/4K
            -- sizing, and a boolean safety checker. Its output is natively PNG.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 10 then
                error("Seedream 5.0 Lite accepts at most 10 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "image_size", params.seedream5lite_image_size)
            apply_bool(payload, "enable_safety_checker", params.seedream5lite_enable_safety_checker)
            mah.log("info", "[fal.ai] build_request: Seedream 5.0 Lite edit mode, image_count=" .. #image_urls .. ", size=" .. tostring(payload.image_size))
            return FAL_ENDPOINTS.seedream5lite, payload

        elseif model == "gptimage2" then
            -- GptImage2EditInput sizes the output with an image_size enum (no
            -- aspect_ratio / resolution) and has no safety_tolerance; `quality`
            -- is the cost/detail dial. Accepts up to 16 reference images.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "image_size", params.gptimage2_image_size)
            apply_str(payload, "quality", params.gptimage2_quality)
            apply_str(payload, "output_format", params.gptimage2_output_format)
            apply_str(payload, "background", params.gptimage2_background)
            if payload.background == "transparent" and payload.output_format == "jpeg" then
                payload.output_format = "png"
            end
            mah.log("info", "[fal.ai] build_request: gptimage2 edit mode, image_count=" .. #image_urls .. ", size=" .. tostring(payload.image_size) .. ", quality=" .. tostring(payload.quality))
            return FAL_ENDPOINTS.gptimage2, payload

        elseif model == "seedream5" then
            -- SeedreamV5ProEditInput: image_size enum (its auto_1K / auto_2K keep
            -- the source's ratio and only set the target area), output_format is
            -- jpeg|png only, and the safety switch is a boolean, not a tolerance.
            -- Uses the last 10 images if more are sent.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "image_size", params.seedream5_image_size)
            apply_str(payload, "output_format", params.seedream5_output_format)
            apply_bool(payload, "enable_safety_checker", params.seedream5_enable_safety_checker)
            mah.log("info", "[fal.ai] build_request: seedream5 edit mode, image_count=" .. #image_urls .. ", size=" .. tostring(payload.image_size) .. ", safety_checker=" .. tostring(payload.enable_safety_checker))
            return FAL_ENDPOINTS.seedream5, payload

        elseif model == "grok2" then
            -- GrokImagineImageV20EditInput: its own aspect_ratio enum (2:1, 20:9,
            -- 19.5:9 … 1:2 — no 21:9 / 5:4 / 4:5), lowercase '1k'/'2k' resolution,
            -- and a low|medium quality dial in place of a safety tolerance.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            -- The picker's max is a single number shared by every model, so it
            -- cannot hold this model to its own ceiling of 3. Say so plainly
            -- rather than letting fal.ai reject the request opaquely.
            if #image_urls > 3 then
                error("Grok Imagine 2.0 accepts at most 3 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            apply_str(payload, "aspect_ratio", params.grok2_aspect_ratio)
            apply_str(payload, "resolution", params.grok2_resolution)
            apply_str(payload, "quality", params.grok2_quality)
            apply_str(payload, "output_format", params.grok2_output_format)
            mah.log("info", "[fal.ai] build_request: grok2 edit mode, image_count=" .. #image_urls .. ", aspect=" .. tostring(payload.aspect_ratio) .. ", res=" .. tostring(payload.resolution) .. ", quality=" .. tostring(payload.quality))
            return FAL_ENDPOINTS.grok2, payload

        elseif model == "nanobanana_lite" then
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {image_urls = image_urls, prompt = prompt}
            apply_str(payload, "aspect_ratio", params.nanobanana_lite_aspect_ratio)
            apply_str(payload, "output_format", params.nanobanana_lite_output_format)
            apply_str(payload, "safety_tolerance", params.nanobanana_lite_safety_tolerance)
            apply_num(payload, "seed", params.nanobanana_lite_seed)
            if params.nanobanana_lite_thinking_level ~= "off" then
                apply_str(payload, "thinking_level", params.nanobanana_lite_thinking_level)
            end
            apply_str(payload, "system_prompt", params.nanobanana_lite_system_prompt)
            apply_bool(payload, "limit_generations", params.nanobanana_lite_limit_generations)
            mah.log("info", "[fal.ai] build_request: Nano Banana Lite, image_count=" .. #image_urls)
            return FAL_ENDPOINTS.nanobanana_lite, payload

        elseif model == "muse" then
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {image_urls = image_urls, prompt = prompt}
            if params.muse_aspect_ratio ~= "auto" then
                apply_str(payload, "aspect_ratio", params.muse_aspect_ratio)
            end
            apply_str(payload, "output_format", params.muse_output_format)
            mah.log("info", "[fal.ai] build_request: Meta Muse, image_count=" .. #image_urls)
            return FAL_ENDPOINTS.muse, payload

        elseif model == "fibo15" then
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 4 then
                error("Bria Fibo Edit 1.5 accepts at most 4 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, instruction = prompt}
            if params.fibo15_aspect_ratio ~= "auto" then
                apply_str(payload, "aspect_ratio", params.fibo15_aspect_ratio)
            end
            apply_num(payload, "seed", params.fibo15_seed)
            mah.log("info", "[fal.ai] build_request: Bria Fibo Edit 1.5, image_count=" .. #image_urls)
            return FAL_ENDPOINTS.fibo15, payload

        elseif model == "nanobanana21" then
            -- Nano Banana 2.1 keeps Nano Banana 2's field names, but its
            -- resolution enum starts at 1K and its thinking enum has no "off":
            -- minimal|medium|high, defaulting to medium.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 14 then
                error("Nano Banana 2.1 accepts at most 14 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, prompt = prompt}
            apply_str(payload, "aspect_ratio", params.nanobanana21_aspect_ratio)
            apply_str(payload, "resolution", params.nanobanana21_resolution)
            apply_str(payload, "output_format", params.nanobanana21_output_format)
            apply_str(payload, "safety_tolerance", params.nanobanana21_safety_tolerance)
            apply_num(payload, "seed", params.nanobanana21_seed)
            apply_str(payload, "thinking_level", params.nanobanana21_thinking_level)
            apply_str(payload, "system_prompt", params.nanobanana21_system_prompt)
            apply_bool(payload, "enable_web_search", params.nanobanana21_enable_web_search)
            apply_bool(payload, "limit_generations", params.nanobanana21_limit_generations)
            mah.log("info", "[fal.ai] build_request: Nano Banana 2.1 edit mode, image_count=" .. #image_urls .. ", aspect=" .. tostring(payload.aspect_ratio) .. ", res=" .. tostring(payload.resolution))
            return FAL_ENDPOINTS.nanobanana21, payload

        elseif model == "flux3" then
            -- FLUX 3 Image Edit: up to 10 references, a lowercase resolution
            -- enum (512sq/768sq are square presets), and an integer 0-4
            -- safety_tolerance rather than the string enums of FLUX.2. No seed.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 10 then
                error("FLUX 3 accepts at most 10 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, prompt = prompt}
            apply_str(payload, "aspect_ratio", params.flux3_aspect_ratio)
            apply_str(payload, "resolution", params.flux3_resolution)
            apply_bool(payload, "enable_prompt_expansion", params.flux3_enable_prompt_expansion)
            apply_num(payload, "safety_tolerance", params.flux3_safety_tolerance)
            apply_str(payload, "output_format", params.flux3_output_format)
            mah.log("info", "[fal.ai] build_request: FLUX 3 edit mode, image_count=" .. #image_urls .. ", aspect=" .. tostring(payload.aspect_ratio) .. ", res=" .. tostring(payload.resolution))
            return FAL_ENDPOINTS.flux3, payload

        elseif model == "flux3klein" then
            -- FLUX.3 Klein Edit: up to 10 references, sized from the first
            -- reference unless an image_size preset is chosen, with a boolean
            -- safety checker. Its bounding-box controls are not exposed here.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 10 then
                error("FLUX.3 Klein accepts at most 10 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, prompt = prompt, num_images = 1}
            if params.flux3klein_image_size ~= "auto" then
                apply_str(payload, "image_size", params.flux3klein_image_size)
            end
            apply_bool(payload, "enable_prompt_expansion", params.flux3klein_enable_prompt_expansion)
            apply_num(payload, "seed", params.flux3klein_seed)
            apply_bool(payload, "enable_safety_checker", params.flux3klein_enable_safety_checker)
            apply_str(payload, "output_format", params.flux3klein_output_format)
            mah.log("info", "[fal.ai] build_request: FLUX.3 Klein edit mode, image_count=" .. #image_urls .. ", size=" .. tostring(payload.image_size))
            return FAL_ENDPOINTS.flux3klein, payload

        elseif model == "krea3" then
            -- Krea 3 Edit: 1-8 references, a berry (quality) / jam (speed)
            -- variant switch, and a reasoning level. negative_prompt is read
            -- by berry only, so it is not sent with jam.
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            if #image_urls > 8 then
                error("Krea 3 accepts at most 8 input images, but "
                    .. #image_urls .. " were sent. Remove some from Additional Images.")
            end
            local payload = {image_urls = image_urls, prompt = prompt}
            apply_str(payload, "model", params.krea3_model)
            apply_str(payload, "image_size", params.krea3_image_size)
            apply_str(payload, "reasoning_level", params.krea3_reasoning_level)
            if payload.model ~= "jam" then
                apply_str(payload, "negative_prompt", params.krea3_negative_prompt)
            end
            apply_num(payload, "seed", params.krea3_seed)
            apply_bool(payload, "enable_safety_checker", params.krea3_enable_safety_checker)
            apply_str(payload, "output_format", params.krea3_output_format)
            mah.log("info", "[fal.ai] build_request: Krea 3 edit mode, image_count=" .. #image_urls .. ", variant=" .. tostring(payload.model) .. ", reasoning=" .. tostring(payload.reasoning_level))
            return FAL_ENDPOINTS.krea3, payload

        else
            -- flux2 turbo / flux2pro: image_urls + prompt. Schemas diverge:
            --   Flux2TurboEditImageInput  has guidance_scale (number) but NO safety_tolerance.
            --   Flux2ProImageEditInput    has safety_tolerance (string enum '1'..'5') but NO guidance_scale.
            local endpoint = FAL_ENDPOINTS[model] or FAL_ENDPOINTS.flux2
            local image_urls = edit_image_urls(data_uri, extra_data_uris)
            local payload = {
                image_urls = image_urls,
                prompt = prompt,
            }
            if model == "flux2pro" or model == "flux2max" then
                local prefix = model == "flux2max" and "flux2max" or "flux2pro"
                apply_str(payload, "image_size", params[prefix .. "_image_size"])
                apply_str(payload, "output_format", params[prefix .. "_output_format"])
                apply_str(payload, "safety_tolerance", params[prefix .. "_safety_tolerance"])
                apply_num(payload, "seed", params[prefix .. "_seed"])
                apply_bool(payload, "enable_safety_checker", params[prefix .. "_enable_safety_checker"])
            elseif model == "flux2flash" then
                if #image_urls > 4 then
                    error("FLUX.2 Flash accepts at most 4 input images, but "
                        .. #image_urls .. " were sent. Remove some from Additional Images.")
                end
                payload.guidance_scale = tonumber(params.flux2flash_guidance_scale) or 2.5
                apply_str(payload, "image_size", params.flux2flash_image_size)
                apply_str(payload, "output_format", params.flux2flash_output_format)
                apply_num(payload, "seed", params.flux2flash_seed)
                apply_bool(payload, "enable_prompt_expansion", params.flux2flash_enable_prompt_expansion)
                apply_bool(payload, "enable_safety_checker", params.flux2flash_enable_safety_checker)
            elseif model == "flux2flex" then
                payload.guidance_scale = tonumber(params.flux2flex_guidance_scale) or 3.5
                payload.num_inference_steps = tonumber(params.flux2flex_num_inference_steps) or 28
                apply_str(payload, "image_size", params.flux2flex_image_size)
                apply_str(payload, "output_format", params.flux2flex_output_format)
                apply_str(payload, "safety_tolerance", params.flux2flex_safety_tolerance)
                apply_num(payload, "seed", params.flux2flex_seed)
                apply_bool(payload, "enable_safety_checker", params.flux2flex_enable_safety_checker)
            else
                if #image_urls > 4 then
                    error("FLUX.2 Turbo accepts at most 4 input images, but "
                        .. #image_urls .. " were sent. Remove some from Additional Images.")
                end
                payload.guidance_scale = tonumber(params.flux2_guidance_scale) or 2.5
                apply_str(payload, "image_size", params.flux2_image_size)
                apply_str(payload, "output_format", params.flux2_output_format)
                apply_num(payload, "seed", params.flux2_seed)
                apply_bool(payload, "enable_prompt_expansion", params.flux2_enable_prompt_expansion)
                apply_bool(payload, "enable_safety_checker", params.flux2_enable_safety_checker)
            end
            mah.log("info", "[fal.ai] build_request: using endpoint=" .. endpoint .. ", image_count=" .. #image_urls .. ", image_size=" .. tostring(payload.image_size) .. ", output_format=" .. tostring(payload.output_format) .. ", safety=" .. tostring(payload.safety_tolerance) .. ", guidance=" .. tostring(payload.guidance_scale))
            return endpoint, payload
        end

    elseif action_id == "polish" then
        local model = params.model or "post_processing"
        if model == "topaz_sharpen" then
            local payload = {image_url = data_uri}
            apply_str(payload, "model", params.topaz_sharpen_model)
            apply_str(payload, "output_format", params.topaz_sharpen_output_format)
            mah.log("info", "[fal.ai] build_request: Topaz Sharpen model=" .. tostring(payload.model))
            return FAL_ENDPOINTS.topaz_sharpen, payload
        end
        -- post-processing: sharpen / grain / etc. We expose only the sharpen
        -- group since that's the useful follow-up after a denoise pass; the
        -- model has ~50 other params left at their defaults (all gated by
        -- enable_* flags, all default off).
        local payload = {image_url = data_uri, enable_sharpen = true}
        apply_str(payload, "sharpen_mode", params.sharpen_mode)
        apply_num(payload, "sharpen_radius", params.sharpen_radius)
        apply_num(payload, "sharpen_alpha", params.sharpen_alpha)
        apply_num(payload, "noise_radius", params.noise_radius)
        apply_num(payload, "preserve_edges", params.preserve_edges)
        apply_num(payload, "smart_sharpen_strength", params.smart_sharpen_strength)
        apply_num(payload, "smart_sharpen_ratio", params.smart_sharpen_ratio)
        apply_num(payload, "cas_amount", params.cas_amount)
        mah.log("info", "[fal.ai] build_request: post-processing sharpen mode=" .. tostring(payload.sharpen_mode))
        return FAL_ENDPOINTS.post_processing, payload

    elseif action_id == "vectorize" then
        local model = params.model or "recraft"
        if model == "recraft_pro" then
            local payload = {image_url = data_uri}
            apply_str(payload, "shape_stacking", params.recraft_pro_shape_stacking)
            apply_bool(payload, "enable_safety_checker", params.recraft_pro_enable_safety_checker)
            mah.log("info", "[fal.ai] build_request: action=vectorize, endpoint=" .. FAL_ENDPOINTS.recraft_vectorize_pro)
            return FAL_ENDPOINTS.recraft_vectorize_pro, payload
        elseif model == "ideogram_vector" then
            local payload = {image_url = data_uri}
            apply_str(payload, "mode", params.ideogram_vector_mode)
            mah.log("info", "[fal.ai] build_request: action=vectorize, endpoint=" .. FAL_ENDPOINTS.ideogram_vector)
            return FAL_ENDPOINTS.ideogram_vector, payload
        end
        mah.log("info", "[fal.ai] build_request: action=vectorize, endpoint=" .. FAL_ENDPOINTS.vectorize)
        return FAL_ENDPOINTS.vectorize, {image_url = data_uri}

    else
        mah.log("error", "[fal.ai] build_request: unknown action_id=" .. tostring(action_id))
        return nil, nil
    end
end

-- Extract result image URL from API response
local function get_result_url(result)
    if result.image and result.image.url then
        mah.log("info", "[fal.ai] get_result_url: found single image URL: " .. result.image.url:sub(1, 120))
        return result.image.url
    end
    if result.images and type(result.images) == "table" then
        mah.log("info", "[fal.ai] get_result_url: found images array with " .. #result.images .. " entries")
        if result.images[1] and result.images[1].url then
            mah.log("info", "[fal.ai] get_result_url: using first image URL: " .. result.images[1].url:sub(1, 120))
            return result.images[1].url
        end
    end
    mah.log("error", "[fal.ai] get_result_url: no image URL found in response")
    return nil
end

-- Generate output resource name
local function generate_name(original, action_id)
    local name = original:match("^(.+)%.[^%.]+$") or original
    local ext = original:match("%.([^%.]+)$") or "png"
    if action_id == "vectorize" then
        ext = "svg"
    end
    return name .. "_" .. action_id .. "." .. ext
end

-- Create a new resource from a remote URL, copying name (with action suffix),
-- description, owner, meta, tags, groups, and notes from the source resource.
-- Used by vectorize (always) and by other actions when output_mode="clone".
local function create_clone_from_url(resource_id, result_url, action_id)
    local resource_info = mah.db.get_resource(resource_id)
    local original_name = (resource_info and resource_info.name) or ("resource_" .. tostring(resource_id) .. ".png")
    local new_name = generate_name(original_name, action_id)
    mah.log("info", "[fal.ai] create_clone: " .. action_id .. " -> new resource " .. new_name)

    local create_opts = {
        name = new_name,
        description = (resource_info and resource_info.description) or "",
    }
    if resource_info then
        if resource_info.owner_id then
            create_opts.owner_id = resource_info.owner_id
        end
        if resource_info.meta and resource_info.meta ~= "" and resource_info.meta ~= "{}" then
            create_opts.meta = resource_info.meta
        end
        if resource_info.tags then
            local tag_ids = {}
            for _, t in ipairs(resource_info.tags) do
                tag_ids[#tag_ids + 1] = t.id
            end
            if #tag_ids > 0 then
                create_opts.tags = tag_ids
            end
        end
        if resource_info.groups then
            local group_ids = {}
            for _, g in ipairs(resource_info.groups) do
                group_ids[#group_ids + 1] = g.id
            end
            if #group_ids > 0 then
                create_opts.groups = group_ids
            end
        end
    end

    local new_resource, create_err = mah.db.create_resource_from_url(result_url, create_opts)
    if not new_resource then
        mah.log("error", "[fal.ai] create_clone: failed to save: " .. (create_err or "unknown error"))
        error("Failed to save result: " .. (create_err or "unknown error"))
    end

    -- Mirror notes from the source resource
    if resource_info and resource_info.notes then
        for _, n in ipairs(resource_info.notes) do
            mah.db.add_resources_to_note(n.id, {new_resource.id})
        end
    end

    mah.log("info", "[fal.ai] create_clone: created resource #" .. tostring(new_resource.id) .. " from " .. action_id .. " of resource #" .. tostring(resource_id))
    return new_resource
end

-- Submit a request to the fal.ai queue API and poll until COMPLETED.
-- Avoids the 120s sync timeout on `fal.run/` (cold starts on less-popular models
-- like nafnet/denoise can exceed it). Returns the parsed result table on success;
-- on failure raises via error() with a descriptive message.
--
-- Polling cadence: every 0.5s, then every 1s after the first 10s and every 2s
-- after the first minute; capped at 15min total. A status call is a small GET,
-- and the old 1s..5s ramp added up to 5s of waiting after fal had finished.
-- The progress range [progress_start, progress_end] is reported via mah.job_progress
-- (if job_id is provided) as the request moves IN_QUEUE -> IN_PROGRESS -> COMPLETED.
local function fal_submit_and_wait(endpoint, payload, api_key, job_id, progress_start, progress_end)
    local headers = fal_request_headers(api_key)
    local payload_json = mah.json.encode(payload)
    local submit_url = "https://queue.fal.run/" .. endpoint
    mah.log("info", "[fal.ai] queue submit: POST " .. submit_url .. " (payload=" .. #payload_json .. " bytes)")

    local resp = mah.http.post_sync(submit_url, payload_json, {headers = headers, timeout = 60})
    if resp.error then
        error("HTTP submit failed: " .. resp.error)
    end
    if resp.status_code ~= 200 and resp.status_code ~= 201 then
        error("API submit error (status " .. tostring(resp.status_code) .. "): " .. (resp.body or ""):sub(1, 500))
    end

    local submit_result = mah.json.decode(resp.body)
    if not submit_result or not submit_result.status_url or not submit_result.response_url then
        error("Submit response missing status_url/response_url: " .. (resp.body or ""):sub(1, 300))
    end

    local request_id = submit_result.request_id or "?"
    mah.log("info", "[fal.ai] queue submit: request_id=" .. request_id .. ", status_url=" .. submit_result.status_url)

    local span = (progress_end or 70) - (progress_start or 20)
    if span < 0 then span = 0 end

    -- Poll until terminal state. 15 min cap = plenty for any current fal.ai model.
    local max_wait_s = 15 * 60
    local elapsed = 0
    local last_status = ""
    while elapsed < max_wait_s do
        local delay = 0.5
        if elapsed >= 60 then delay = 2 elseif elapsed >= 10 then delay = 1 end
        mah.sleep(delay)
        elapsed = elapsed + delay

        local status_resp = mah.http.get_sync(submit_result.status_url, {headers = headers, timeout = 30})
        if status_resp.error then
            mah.log("warn", "[fal.ai] queue poll: transient error, will retry: " .. status_resp.error)
        elseif status_resp.status_code == 200 then
            local s = mah.json.decode(status_resp.body) or {}
            if s.status ~= last_status then
                mah.log("info", "[fal.ai] queue poll: request_id=" .. request_id .. " status=" .. tostring(s.status) .. " (elapsed=" .. elapsed .. "s)")
                last_status = s.status or ""
            end
            if s.status == "COMPLETED" then
                if job_id then
                    mah.job_progress(job_id, (progress_start or 20) + span, "Fetching result...")
                end
                local result_resp = mah.http.get_sync(submit_result.response_url, {headers = headers, timeout = 60})
                if result_resp.error then
                    error("HTTP result fetch failed: " .. result_resp.error)
                end
                if result_resp.status_code ~= 200 then
                    error("API result error (status " .. tostring(result_resp.status_code) .. "): " .. (result_resp.body or ""):sub(1, 500))
                end
                local result = mah.json.decode(result_resp.body)
                if not result then
                    error("Failed to parse result body")
                end
                if result.error then
                    error("fal.ai reported error: " .. tostring(result.error))
                end
                return result
            elseif s.status == "IN_QUEUE" then
                if job_id and span > 0 then
                    mah.job_progress(job_id, (progress_start or 20), "Queued (position " .. tostring(s.queue_position or 0) .. ")...")
                end
            elseif s.status == "IN_PROGRESS" then
                if job_id and span > 0 then
                    -- Crude linear ramp toward progress_end - 5; we don't know real %.
                    local pct = (progress_start or 20) + math.floor(span * 0.6)
                    mah.job_progress(job_id, pct, "Processing on fal.ai...")
                end
            elseif s.status == "FAILED" or s.status == "CANCELLED" then
                error("fal.ai request " .. tostring(s.status) .. ": " .. (status_resp.body or ""):sub(1, 500))
            end
        else
            mah.log("warn", "[fal.ai] queue poll: status=" .. tostring(status_resp.status_code) .. ", body=" .. (status_resp.body or ""):sub(1, 200))
        end
    end

    error("fal.ai request timed out after " .. max_wait_s .. "s (request_id=" .. request_id .. ")")
end

-- Call fal.ai API and create a new resource from the result
local function process_image(resource_id, action_id, params, api_key, job_id)
    mah.log("info", "[fal.ai] process_image: resource_id=" .. tostring(resource_id) .. ", action=" .. action_id)

    if job_id then
        mah.job_progress(job_id, 10, "Loading image...")
    end

    -- Build data URI (validates format; raises on failure so pcall in make_handler catches it)
    mah.log("info", "[fal.ai] process_image: loading resource data for resource #" .. tostring(resource_id))
    local data_uri, mime_type = build_data_uri(resource_id)
    mah.log("info", "[fal.ai] process_image: data URI built, total size=" .. #data_uri .. " bytes, mime=" .. mime_type)

    -- Recraft upscalers require PNG. Convert before submitting so JPEG and
    -- other supported raster resources work without an avoidable paid failure.
    if action_id == "upscale" and (params.model == "recraft_crisp" or params.model == "recraft_creative") then
        local png_uri, conversion_err = mah.image.to_png(data_uri)
        if not png_uri then
            error("Recraft requires PNG input; conversion failed: " .. tostring(conversion_err))
        end
        data_uri = png_uri
    end

    -- Pre-pad image for photo_restoration to prevent aspect ratio warping.
    -- The model always reshapes output to the selected fixed ratio, so
    -- adding white borders to the input ensures the content stays proportional.
    if action_id == "restore" and (params.model or "photo_restoration") == "photo_restoration" then
        local ratio = params.aspect_ratio
        if ratio == nil or ratio == "" or ratio == "auto" then
            ratio = auto_aspect_ratio_for(resource_id)
        end
        if ratio then
            if job_id then
                mah.job_progress(job_id, 12, "Padding image to " .. ratio .. "...")
            end
            -- The Go binding returns (padded_uri, w, h) on success or (nil, err)
            -- on failure -- it does NOT raise, so pcall reports ok=true even when
            -- padding failed. Guard on `padded` being non-nil, otherwise we'd
            -- silently null out data_uri and send the API a payload with no image.
            local ok, padded, w_or_err, h = pcall(mah.image.pad_to_aspect_ratio, data_uri, ratio)
            if ok and padded then
                mah.log("info", "[fal.ai] process_image: padded to " .. ratio .. " (" .. tostring(w_or_err) .. "x" .. tostring(h) .. ")")
                data_uri = padded
            else
                mah.log("warn", "[fal.ai] process_image: padding failed (" .. tostring(padded or w_or_err) .. "), sending original")
            end
        end
    end

    -- Build the full image-URI list for multi-image actions (every edit model except flux1dev).
    -- extra_images uses default="trigger" so the frontend prefills the source resource; the handler
    -- iterates that list directly (no re-prepending). When show_when hides the param (e.g. flux1dev
    -- or non-edit actions), params.extra_images is nil and we fall back to source-only.
    local all_image_uris = {}
    local extras = params.extra_images
    if extras and #extras > 0 then
        mah.log("info", "[fal.ai] process_image: loading " .. #extras .. " extra image(s)")
        -- The picker includes the triggering image by default. Reuse data
        -- already loaded in this request instead of reading/base64-encoding
        -- the same file again; keep the user's selected order intact.
        local loaded_uris = {[resource_id] = data_uri}
        for i, eid in ipairs(extras) do
            if job_id then
                mah.job_progress(job_id, 12 + math.floor(6 * (i - 1) / #extras),
                    "Loading selected image " .. i .. " of " .. #extras .. "...")
            end
            local du = loaded_uris[eid]
            if not du then
                du = build_data_uri(eid)
                loaded_uris[eid] = du
            end
            all_image_uris[#all_image_uris + 1] = du
        end
    else
        -- show_when hid the param for this model (e.g. flux1dev), or user cleared it.
        all_image_uris[1] = data_uri
    end

    if job_id then
        mah.job_progress(job_id, 18, "Uploading image to fal.ai...")
    end
    -- The source goes first so data_uri can take its URL from the same pass;
    -- it is usually in all_image_uris already and is then uploaded once.
    local inputs = {data_uri}
    for _, uri in ipairs(all_image_uris) do inputs[#inputs + 1] = uri end
    if upload_inputs(inputs, api_key) then
        data_uri = table.remove(inputs, 1)
        all_image_uris = inputs
        mah.log("info", "[fal.ai] process_image: uploaded " .. #all_image_uris .. " image(s) to fal's CDN")
    end

    -- Build API request
    local endpoint, payload = build_request(action_id, data_uri, params, resource_id, all_image_uris)
    if not endpoint then
        mah.log("error", "[fal.ai] process_image: unknown action " .. action_id)
        error("Unknown action: " .. action_id)
    end

    if job_id then
        mah.job_progress(job_id, 20, "Submitting to fal.ai...")
    end

    -- Use queue API + polling so cold-starts >120s (e.g. nafnet/denoise) don't time out.
    local result = fal_submit_and_wait(endpoint, payload, api_key, job_id, 20, 70)

    if result.msg and result.msg ~= "" then
        mah.log("error", "[fal.ai] process_image: API returned message: " .. result.msg)
        error(result.msg)
    end

    -- Get result URL
    local result_url = get_result_url(result)
    if not result_url then
        mah.log("error", "[fal.ai] process_image: no image URL in API response")
        error("No image URL in API response")
    end

    if job_id then
        mah.job_progress(job_id, 85, "Saving result...")
    end

    -- Vectorize is forced to clone (output is SVG, can't be a version of a raster).
    -- For everything else honor the user's `output_mode` choice; default is "version".
    local output_mode = params.output_mode or "version"
    if action_id == "vectorize" then output_mode = "clone" end

    if output_mode == "clone" then
        local new_resource = create_clone_from_url(resource_id, result_url, action_id)
        return {id = new_resource.id, resource_id = new_resource.id, is_new_resource = true}
    end

    -- Add as new version of the original resource
    local comment = "fal.ai " .. action_id
    if action_id == "edit" and (params.prompt or "") ~= "" then
        comment = comment .. ": " .. params.prompt:sub(1, 100)
    end
    mah.log("info", "[fal.ai] process_image: adding version to resource #" .. tostring(resource_id) .. " (" .. comment .. ")")

    local version, ver_err = mah.db.add_resource_version_from_url(resource_id, result_url, comment)

    if not version then
        mah.log("error", "[fal.ai] process_image: failed to add version: " .. (ver_err or "unknown error"))
        error("Failed to add version: " .. (ver_err or "unknown error"))
    end

    mah.log("info", "[fal.ai] process_image: added version #" .. tostring(version.version_number) .. " to resource #" .. tostring(resource_id))
    return {id = version.id, resource_id = resource_id, version_number = version.version_number}
end

-- Common action handler for image processing actions
local function make_handler(action_id)
    return function(ctx)
        mah.log("info", "[fal.ai] handler invoked: action=" .. action_id .. ", entity_id=" .. tostring(ctx.entity_id) .. ", job_id=" .. tostring(ctx.job_id))

        local api_key = mah.get_setting("api_key")
        if not api_key or api_key == "" then
            mah.log("error", "[fal.ai] handler: API key not configured")
            return {success = false, message = "FAL.AI API key not configured. Set it in plugin settings."}
        end
        mah.log("info", "[fal.ai] handler: API key loaded (length=" .. #api_key .. ")")

        local resource_id = ctx.entity_id
        local params = ctx.params or {}
        local job_id = ctx.job_id

        -- Log params
        local param_parts = {}
        for k, v in pairs(params) do
            param_parts[#param_parts + 1] = k .. "=" .. tostring(v)
        end
        if #param_parts > 0 then
            mah.log("info", "[fal.ai] handler: params: " .. table.concat(param_parts, ", "))
        end

        local ok, result = pcall(process_image, resource_id, action_id, params, api_key, job_id)

        if ok then
            local resource_id = result.resource_id or ctx.entity_id
            if result.is_new_resource then
                mah.log("info", "[fal.ai] handler: " .. action_id .. " completed, created resource #" .. tostring(result.id))
                if job_id then
                    mah.job_complete(job_id, {message = "Done! Created resource #" .. tostring(result.id)})
                end
                return {
                    success = true,
                    message = "Created resource #" .. tostring(result.id),
                    redirect = "/resource?id=" .. tostring(result.id),
                }
            else
                mah.log("info", "[fal.ai] handler: " .. action_id .. " completed, added version to resource #" .. tostring(resource_id))
                if job_id then
                    mah.job_complete(job_id, {message = "Done! Added version to resource #" .. tostring(resource_id)})
                end
                return {
                    success = true,
                    message = "Added version to resource #" .. tostring(resource_id),
                    redirect = "/resource?id=" .. tostring(resource_id),
                }
            end
        else
            local err_msg = tostring(result)
            mah.log("error", "[fal.ai] handler: " .. action_id .. " FAILED for resource #" .. tostring(resource_id) .. ": " .. err_msg)
            if job_id then
                mah.job_fail(job_id, err_msg)
            end
            return {success = false, message = err_msg}
        end
    end
end

-- Image content types for filters (detail view filtering)
local IMAGE_CONTENT_TYPES = {
    "image/jpeg", "image/png", "image/webp", "image/gif",
    "image/tiff", "image/bmp",
}

-- Shared "Save Result As" toggle: version (default) vs clone (new resource).
-- Vectorize doesn't expose this since it always clones (output is SVG).
local OUTPUT_MODE_PARAM = {
    name = "output_mode", type = "select", label = "Save Result As",
    default = "version", options = {"version", "clone"},
    description = "version adds the result to this resource; clone creates a separate resource and copies its metadata and relationships.",
}

-- The Generate form's aspect-ratio control mapped onto the `image_size` enum used
-- by the text-to-image models that have no aspect_ratio field at all. 3:2 and 2:3
-- have no exact member in the standard fal enum, so they take the closest preset.
local GENERATE_IMAGE_SIZE = {
    ["1:1"]  = "square_hd",
    ["16:9"] = "landscape_16_9",
    ["4:3"]  = "landscape_4_3",
    ["3:2"]  = "landscape_4_3",
    ["9:16"] = "portrait_16_9",
    ["3:4"]  = "portrait_4_3",
    ["2:3"]  = "portrait_4_3",
}

-- Microsoft MAI-Image-2.7 declares explicit 3:2 / 2:3 presets too.
local GENERATE_MAI27_IMAGE_SIZE = {
    ["1:1"]  = "square_hd",
    ["16:9"] = "landscape_16_9",
    ["4:3"]  = "landscape_4_3",
    ["3:2"]  = "landscape_3_2",
    ["9:16"] = "portrait_16_9",
    ["3:4"]  = "portrait_4_3",
    ["2:3"]  = "portrait_3_2",
}

local RESOLUTION_RANK = {["0.5K"] = 1, ["1K"] = 2, ["2K"] = 3, ["4K"] = 4, ["8K"] = 5}

local function optional_choice(value, omitted)
    if value == omitted or value == "" then return nil end
    return value
end

-- Generate-page style references arrive as a comma- or whitespace-separated
-- list because the page has no resource context from which to upload files.
local function split_urls(value)
    local urls = {}
    for url in tostring(value or ""):gmatch("[^,%s]+") do
        urls[#urls + 1] = url
    end
    return urls
end

local function parse_hex_color(value)
    local hex = tostring(value or ""):match("^#?(%x%x%x%x%x%x)$")
    if not hex then return nil end
    return {
        r = tonumber(hex:sub(1, 2), 16),
        g = tonumber(hex:sub(3, 4), 16),
        b = tonumber(hex:sub(5, 6), 16),
    }
end

local function parse_hex_colors(value)
    local colors = {}
    for token in tostring(value or ""):gmatch("[^,%s]+") do
        local color = parse_hex_color(token)
        if not color then
            error("Recraft colors must be six-digit hex values, such as #2f80ed.")
        end
        colors[#colors + 1] = color
    end
    return colors
end

local function jpeg_or_png(value)
    if value == "png" then return "png" end
    return "jpeg"
end

-- Snap the form's resolution to the nearest member of the enum a given model
-- accepts, so asking a 2K-max model for 4K yields 2K rather than its floor.
local function nearest_resolution(resolution, allowed)
    local want = RESOLUTION_RANK[resolution] or RESOLUTION_RANK["1K"]
    local best, best_diff = allowed[1], math.huge
    for _, r in ipairs(allowed) do
        local d = math.abs(RESOLUTION_RANK[r] - want)
        if d < best_diff then
            best, best_diff = r, d
        end
    end
    return best
end

local GENERATE_SEEDREAM_LITE_IMAGE_SIZES = {
    square_hd = true, square = true, portrait_4_3 = true, portrait_16_9 = true,
    landscape_4_3 = true, landscape_16_9 = true,
    auto_2K = true, auto_3K = true, auto_4K = true,
}

-- Text-to-image models offered by the Generate page. The page renders a shared
-- form whose controls dynamically filter to the selected model's `fields`, and
-- each entry owns its endpoint and maps the shared controls onto its live
-- fal.ai schema — a field the schema does not declare is never sent.
--
-- Order matters: the first entry is the form's default selection, and `group`
-- organizes the dropdown into `<optgroup>`s.
local GENERATE_MODEL_GROUPS = {
    "Latest Flagships",
    "Style & Design",
    "Previous Generation",
}

local GENERATE_MODELS = {
    -- Latest Flagships
    {
        id = "nanobanana3", label = "Nano Banana 3 (Google)", group = "Latest Flagships",
        info = "Google's latest flagship: 1K-8K output, transparent backgrounds, thinking levels (minimal/medium/high), optional web & image search grounding, and strong typography.",
        endpoint = FAL_ENDPOINTS.nanobanana3_generate,
        fields = {"resolution", "aspect_ratio", "safety_tolerance", "output_format", "background", "seed", "thinking_level", "system_prompt", "enable_web_search", "enable_image_search"},
        build = function(o)
            local format = o.output_format
            if o.background == "transparent" and format == "jpeg" then format = "png" end
            local thinking = o.thinking_level
            if thinking ~= "minimal" and thinking ~= "medium" and thinking ~= "high" then thinking = "medium" end
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K", "4K", "8K"}),
                safety_tolerance = o.safety_tolerance,
                output_format = format,
                background = o.background,
                seed = o.seed,
                thinking_level = thinking,
                system_prompt = optional_choice(o.system_prompt, ""),
                enable_web_search = o.enable_web_search,
                enable_image_search = o.enable_image_search,
                limit_generations = true,
            }
        end,
    },
    {
        id = "flux31", label = "FLUX 3.1 (Black Forest Labs)", group = "Latest Flagships",
        info = "Black Forest Labs' latest high-precision model with 1K-4K output, optional prompt expansion, and a five-level safety tolerance. No seed control.",
        endpoint = FAL_ENDPOINTS.flux31_generate,
        fields = {"resolution", "aspect_ratio", "safety_tolerance", "output_format", "enable_prompt_expansion"},
        build = function(o)
            local safety = math.min((tonumber(o.safety_tolerance) or 3) - 1, 4)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K", "4K"}):lower(),
                enable_prompt_expansion = o.enable_prompt_expansion,
                safety_tolerance = safety,
                output_format = jpeg_or_png(o.output_format),
            }
        end,
    },
    {
        id = "flux31_fast", label = "FLUX 3.1 Fast (Black Forest Labs)", group = "Latest Flagships",
        info = "Fast, lower-cost FLUX 3.1 variant with the same 1K-4K resolution, prompt expansion, and five-level safety tolerance.",
        endpoint = FAL_ENDPOINTS.flux31_fast_generate,
        fields = {"resolution", "aspect_ratio", "safety_tolerance", "output_format", "enable_prompt_expansion"},
        build = function(o)
            local safety = math.min((tonumber(o.safety_tolerance) or 3) - 1, 4)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K", "4K"}):lower(),
                enable_prompt_expansion = o.enable_prompt_expansion,
                safety_tolerance = safety,
                output_format = jpeg_or_png(o.output_format),
            }
        end,
    },
    {
        id = "gptimage26_sunburst", label = "GPT Image 2.6 Sunburst (OpenAI)", group = "Latest Flagships",
        info = "OpenAI's latest high-quality model. Adds independent reasoning effort alongside six quality tiers, transparency, compression, and safety checking.",
        endpoint = FAL_ENDPOINTS.gptimage26_sunburst_generate,
        fields = {"aspect_ratio", "quality", "reasoning_effort", "background", "output_format", "output_compression", "enable_safety_checker"},
        build = function(o)
            local format = o.output_format
            if o.background == "transparent" and format == "jpeg" then format = "png" end
            local compression = (format == "jpeg" or format == "webp") and o.output_compression or nil
            local quality = ({auto = true, low = true, medium = true, high = true, xhigh = true, max = true})[o.quality] and o.quality or "high"
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto",
                quality = quality,
                reasoning_effort = o.reasoning_effort,
                background = o.background,
                output_format = format,
                output_compression = compression,
                enable_safety_checker = o.enable_safety_checker,
            }
        end,
    },
    {
        id = "gptimage26_flare", label = "GPT Image 2.6 Flare (OpenAI)", group = "Latest Flagships",
        info = "OpenAI's latest fast image model. Shares GPT Image 2.6's reasoning effort, six quality tiers, transparency, compression, and safety checker.",
        endpoint = FAL_ENDPOINTS.gptimage26_flare_generate,
        fields = {"aspect_ratio", "quality", "reasoning_effort", "background", "output_format", "output_compression", "enable_safety_checker"},
        build = function(o)
            local format = o.output_format
            if o.background == "transparent" and format == "jpeg" then format = "png" end
            local compression = (format == "jpeg" or format == "webp") and o.output_compression or nil
            local quality = ({auto = true, low = true, medium = true, high = true, xhigh = true, max = true})[o.quality] and o.quality or "high"
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto",
                quality = quality,
                reasoning_effort = o.reasoning_effort,
                background = o.background,
                output_format = format,
                output_compression = compression,
                enable_safety_checker = o.enable_safety_checker,
            }
        end,
    },
    {
        id = "seedream55", label = "Seedream 5.5 (ByteDance)", group = "Latest Flagships",
        info = "ByteDance's latest Seedream flagship with strong layout and typography, optional transparent PNG backgrounds, and built-in safety checking.",
        endpoint = FAL_ENDPOINTS.seedream55_generate,
        fields = {"aspect_ratio", "background", "output_format", "enable_safety_checker"},
        build = function(o)
            local format = jpeg_or_png(o.output_format)
            if o.background == "transparent" then format = "png" end
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto_2K",
                background = o.background,
                output_format = format,
                enable_safety_checker = o.enable_safety_checker,
                watermark = false,
            }
        end,
    },
    {
        id = "muse2", label = "Muse Image 2 (Meta)", group = "Latest Flagships",
        info = "Meta's latest image model, strong at fine detail, text, charts, and arbitrary aspect ratios with fast, low-cost output.",
        endpoint = FAL_ENDPOINTS.muse2_generate,
        fields = {"aspect_ratio", "output_format"},
        build = function(o)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                output_format = o.output_format,
            }
        end,
    },
    {
        id = "ideogram_v46", label = "Ideogram 4.6 (Ideogram)", group = "Latest Flagships",
        info = "Ideogram's latest typography and design model with four quality tiers (very low to high), optional transparency, prompt expansion, and seed.",
        endpoint = FAL_ENDPOINTS.ideogram_v46_generate,
        extension = "",
        fields = {"aspect_ratio", "quality", "background", "enable_prompt_expansion", "seed", "enable_safety_checker"},
        build = function(o)
            local quality_map = {very_low = "very_low", low = "low", medium = "medium", high = "high", xhigh = "high", max = "high", auto = "medium"}
            local bg = (o.background == "transparent" or o.background == "opaque") and o.background or nil
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto",
                quality = quality_map[o.quality] or "medium",
                background = bg,
                enable_prompt_expansion = o.enable_prompt_expansion,
                seed = o.seed,
                num_images = 1,
                enable_safety_checker = o.enable_safety_checker,
            }
        end,
    },
    {
        id = "mai27", label = "MAI-Image-2.7 (Microsoft)", group = "Latest Flagships",
        info = "Microsoft's latest general-purpose image model with 1K/2K presets (including 3:2), transparent background support, and JPEG/PNG/WebP output.",
        endpoint = FAL_ENDPOINTS.mai27_generate,
        fields = {"resolution", "aspect_ratio", "background", "output_format"},
        build = function(o)
            local bg = o.background == "transparent" and "transparent" or "opaque"
            local format = o.output_format
            if bg == "transparent" and format == "jpeg" then format = "png" end
            return {
                prompt = o.prompt,
                image_size = GENERATE_MAI27_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                resolution = nearest_resolution(o.resolution, {"1K", "2K"}),
                background = bg,
                output_format = format,
            }
        end,
    },
    {
        id = "mai27_flash", label = "MAI-Image-2.7 Flash (Microsoft)", group = "Latest Flagships",
        info = "Microsoft's fast, lower-cost MAI-Image-2.7 variant with 1K/2K presets, transparent backgrounds, and JPEG/PNG/WebP output.",
        endpoint = FAL_ENDPOINTS.mai27_flash_generate,
        fields = {"resolution", "aspect_ratio", "background", "output_format"},
        build = function(o)
            local bg = o.background == "transparent" and "transparent" or "opaque"
            local format = o.output_format
            if bg == "transparent" and format == "jpeg" then format = "png" end
            return {
                prompt = o.prompt,
                image_size = GENERATE_MAI27_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                resolution = nearest_resolution(o.resolution, {"1K", "2K"}),
                background = bg,
                output_format = format,
            }
        end,
    },
    {
        id = "fibo2", label = "Bria Fibo 2.0 (Bria)", group = "Latest Flagships",
        info = "Bria's commercially safe licensed-data model with 1K/2K output, optional photographic style presets, and deterministic seed (defaults to 5555).",
        endpoint = FAL_ENDPOINTS.fibo2_generate,
        extension = "",
        fields = {"resolution", "aspect_ratio", "fibo2_style", "seed"},
        build = function(o)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K"}),
                style = optional_choice(o.fibo2_style, ""),
                seed = o.seed or 5555,
            }
        end,
    },
    {
        id = "minimax_h3", label = "MiniMax H3 Image (MiniMax)", group = "Latest Flagships",
        info = "MiniMax's high-resolution model (up to 20 MP) with prompt expansion and JPEG/PNG/WebP output.",
        endpoint = FAL_ENDPOINTS.minimax_h3_generate,
        fields = {"aspect_ratio", "enable_prompt_expansion", "output_format"},
        build = function(o)
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                enable_prompt_expansion = o.enable_prompt_expansion,
                output_format = o.output_format,
                num_images = 1,
            }
        end,
    },
    {
        id = "kling4", label = "Kling Image V4 (Kling)", group = "Latest Flagships",
        info = "Kling's latest text-to-image model supporting native 2K, 4K, and 8K output.",
        endpoint = FAL_ENDPOINTS.kling4_generate,
        extension = "",
        fields = {"resolution", "aspect_ratio"},
        build = function(o)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"2K", "4K", "8K"}),
                result_type = "single",
                num_images = 1,
            }
        end,
    },

    -- Style & Design
    {
        id = "recraft_v41_flash", label = "Recraft V4.1 Flash V2 (Recraft)", group = "Style & Design",
        info = "Recraft's fast latest text-to-image model with preferred hex color palettes, background color control, and safety checking.",
        endpoint = FAL_ENDPOINTS.recraft_v41_flash_generate,
        extension = "webp",
        fields = {"aspect_ratio", "recraft_colors", "recraft_background_color", "enable_safety_checker"},
        build = function(o)
            local colors = parse_hex_colors(o.recraft_colors)
            local background_color = parse_hex_color(o.recraft_background_color)
            if o.recraft_background_color ~= nil and o.recraft_background_color ~= "" and not background_color then
                error("Recraft background color must be a six-digit hex value, such as #ffffff.")
            end
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                enable_safety_checker = o.enable_safety_checker,
                colors = #colors > 0 and colors or nil,
                background_color = background_color,
            }
        end,
    },
    {
        id = "recraft_v4_style", label = "Recraft V4 Style (Recraft)", group = "Style & Design",
        info = "Recraft's style-aware model. Use a saved style ID or up to 10 style reference URLs for consistent brand or illustration treatment.",
        endpoint = FAL_ENDPOINTS.recraft_v4_style_generate,
        extension = "webp",
        fields = {"aspect_ratio", "style_id", "style_match", "style_reference_urls", "recraft_colors", "recraft_background_color", "enable_safety_checker"},
        build = function(o)
            local reference_image_urls = split_urls(o.style_reference_urls)
            local colors = parse_hex_colors(o.recraft_colors)
            local background_color = parse_hex_color(o.recraft_background_color)
            if o.recraft_background_color ~= nil and o.recraft_background_color ~= "" and not background_color then
                error("Recraft background color must be a six-digit hex value, such as #ffffff.")
            end
            if #reference_image_urls > 10 then
                error("Recraft V4 Style accepts at most 10 style reference URLs.")
            end
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                enable_safety_checker = o.enable_safety_checker,
                style_id = optional_choice(o.style_id, ""),
                style_match = optional_choice(o.style_match, ""),
                image_urls = #reference_image_urls > 0 and reference_image_urls or nil,
                colors = #colors > 0 and colors or nil,
                background_color = background_color,
            }
        end,
    },
    {
        id = "recraft_v4_style_pro", label = "Recraft V4 Style Pro (Recraft)", group = "Style & Design",
        info = "Recraft's higher-quality style-aware model. Use a saved style ID or 1-10 style reference URLs for consistent brand or illustration treatment.",
        endpoint = FAL_ENDPOINTS.recraft_v4_style_pro_generate,
        extension = "webp",
        fields = {"aspect_ratio", "style_id", "style_match", "style_reference_urls", "recraft_colors", "recraft_background_color", "enable_safety_checker"},
        build = function(o)
            local reference_image_urls = split_urls(o.style_reference_urls)
            local colors = parse_hex_colors(o.recraft_colors)
            local background_color = parse_hex_color(o.recraft_background_color)
            if o.recraft_background_color ~= nil and o.recraft_background_color ~= "" and not background_color then
                error("Recraft background color must be a six-digit hex value, such as #ffffff.")
            end
            if #reference_image_urls > 10 then
                error("Recraft V4 Style Pro accepts at most 10 style reference URLs.")
            end
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                enable_safety_checker = o.enable_safety_checker,
                style_id = optional_choice(o.style_id, ""),
                style_match = optional_choice(o.style_match, ""),
                image_urls = #reference_image_urls > 0 and reference_image_urls or nil,
                colors = #colors > 0 and colors or nil,
                background_color = background_color,
            }
        end,
    },
    {
        id = "krea3", label = "Krea 3 (Krea)", group = "Style & Design",
        info = "Krea's aesthetic photographic model (~1 MP, billed per megapixel) with seed and safety-checker controls.",
        endpoint = FAL_ENDPOINTS.krea3_generate,
        fields = {"aspect_ratio", "seed", "output_format", "enable_safety_checker"},
        build = function(o)
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                seed = o.seed,
                enable_safety_checker = o.enable_safety_checker,
                output_format = jpeg_or_png(o.output_format),
            }
        end,
    },
    {
        id = "krea2_style", label = "Krea 2 Turbo Style (Krea)", group = "Style & Design",
        info = "Krea 2's fast style-reference model. Requires 1-3 public reference-image URLs and supports speed, style strength, seed, and safety controls.",
        endpoint = FAL_ENDPOINTS.krea2_style_generate,
        fields = {"aspect_ratio", "style_reference_urls", "style_scale", "acceleration", "seed", "output_format", "enable_safety_checker"},
        build = function(o)
            local reference_image_urls = split_urls(o.style_reference_urls)
            if #reference_image_urls < 1 or #reference_image_urls > 3 then
                error("Krea 2 Turbo Style requires 1 to 3 comma-separated style reference URLs.")
            end
            local acceleration = ({none = true, regular = true})[o.acceleration] and o.acceleration or "none"
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                reference_image_urls = reference_image_urls,
                num_images = 1,
                acceleration = acceleration,
                enable_safety_checker = o.enable_safety_checker,
                output_format = jpeg_or_png(o.output_format),
                style_scale = o.style_scale,
                seed = o.seed,
            }
        end,
    },
    {
        id = "qwen3", label = "Qwen Image 3 (Alibaba)", group = "Style & Design",
        info = "Alibaba's image model with prompt expansion, negative prompts (up to 500 chars), seed, and safety control.",
        endpoint = FAL_ENDPOINTS.qwen3_generate,
        fields = {"aspect_ratio", "negative_prompt", "enable_prompt_expansion", "seed", "output_format", "enable_safety_checker"},
        build = function(o)
            if o.negative_prompt and #o.negative_prompt > 500 then
                error("Qwen Image 3 negative prompts are limited to 500 characters.")
            end
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                negative_prompt = optional_choice(o.negative_prompt, ""),
                enable_prompt_expansion = o.enable_prompt_expansion,
                seed = o.seed,
                enable_safety_checker = o.enable_safety_checker,
                output_format = o.output_format,
            }
        end,
    },
    {
        id = "grok2", label = "Grok Imagine Image 2.0 (xAI)", group = "Style & Design",
        info = "xAI's aesthetic image model. Offers 1K/2K and low/medium quality; no seed or safety-tolerance field.",
        endpoint = FAL_ENDPOINTS.grok2_generate,
        fields = {"resolution", "aspect_ratio", "quality", "output_format"},
        build = function(o)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K"}):lower(),
                quality = (o.quality == "low" or o.quality == "very_low") and "low" or "medium",
                output_format = o.output_format,
            }
        end,
    },

    -- Previous Generation
    {
        id = "nanobanana21", label = "Nano Banana 2.1 (Google)", group = "Previous Generation",
        info = "Google's update to Nano Banana 2 with better character consistency, 1K-4K output, web grounding, and minimal/medium/high thinking.",
        endpoint = FAL_ENDPOINTS.nanobanana21_generate,
        fields = {"resolution", "aspect_ratio", "safety_tolerance", "output_format", "seed", "thinking_level", "system_prompt", "enable_web_search"},
        build = function(o)
            local thinking = o.thinking_level
            if thinking ~= "minimal" and thinking ~= "medium" and thinking ~= "high" then thinking = "minimal" end
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K", "4K"}),
                safety_tolerance = o.safety_tolerance,
                output_format = o.output_format,
                seed = o.seed,
                thinking_level = thinking,
                system_prompt = optional_choice(o.system_prompt, ""),
                enable_web_search = o.enable_web_search,
            }
        end,
    },
    {
        id = "nanobanana2", label = "Nano Banana 2 (Google)", group = "Previous Generation",
        info = "Google's previous all-rounder: strong prompt reasoning, typography, optional web grounding, and 0.5K-4K output.",
        endpoint = FAL_ENDPOINTS.nanobanana2_generate,
        fields = {"resolution", "aspect_ratio", "safety_tolerance", "output_format", "seed", "thinking_level", "system_prompt", "enable_web_search"},
        build = function(o)
            local thinking = o.thinking_level
            if thinking == "medium" then thinking = "minimal" end
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"0.5K", "1K", "2K", "4K"}),
                safety_tolerance = o.safety_tolerance,
                output_format = o.output_format,
                seed = o.seed,
                thinking_level = optional_choice(thinking, "off"),
                system_prompt = optional_choice(o.system_prompt, ""),
                enable_web_search = o.enable_web_search,
            }
        end,
    },
    {
        id = "nanobananapro", label = "Nano Banana Pro (Google)", group = "Previous Generation",
        info = "Google's previous high-fidelity model for complex composition and typography (1K-4K, web search, no thinking-level control).",
        endpoint = FAL_ENDPOINTS.nanobananapro_generate,
        fields = {"resolution", "aspect_ratio", "safety_tolerance", "output_format", "seed", "system_prompt", "enable_web_search"},
        build = function(o)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K", "4K"}),
                safety_tolerance = o.safety_tolerance,
                output_format = o.output_format,
                seed = o.seed,
                system_prompt = optional_choice(o.system_prompt, ""),
                enable_web_search = o.enable_web_search,
            }
        end,
    },
    {
        id = "nanobanana_lite", label = "Nano Banana 2 Lite (Google)", group = "Previous Generation",
        info = "Google's speed/cost-focused model. Sub-2-second target latency, optional thinking, and automatic resolution.",
        endpoint = FAL_ENDPOINTS.nanobanana_lite_generate,
        fields = {"aspect_ratio", "safety_tolerance", "output_format", "seed", "thinking_level", "system_prompt"},
        build = function(o)
            local thinking = o.thinking_level
            if thinking == "medium" then thinking = "minimal" end
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                safety_tolerance = o.safety_tolerance,
                output_format = o.output_format,
                seed = o.seed,
                thinking_level = optional_choice(thinking, "off"),
                system_prompt = optional_choice(o.system_prompt, ""),
            }
        end,
    },
    {
        id = "flux3", label = "FLUX 3 (Black Forest Labs)", group = "Previous Generation",
        info = "Black Forest Labs' FLUX 3 model with native 1K-4K output, optional prompt expansion, and five-level safety tolerance. No seed.",
        endpoint = FAL_ENDPOINTS.flux3_generate,
        fields = {"resolution", "aspect_ratio", "safety_tolerance", "output_format", "enable_prompt_expansion"},
        build = function(o)
            local safety = math.min((tonumber(o.safety_tolerance) or 3) - 1, 4)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = nearest_resolution(o.resolution, {"1K", "2K", "4K"}):lower(),
                enable_prompt_expansion = o.enable_prompt_expansion,
                safety_tolerance = safety,
                output_format = jpeg_or_png(o.output_format),
            }
        end,
    },
    {
        id = "flux3klein", label = "FLUX.3 Klein (Black Forest Labs)", group = "Previous Generation",
        info = "The small open-weights FLUX 3: fast and inexpensive, with prompt expansion, seed, safety checker, and WebP output.",
        endpoint = FAL_ENDPOINTS.flux3klein_generate,
        fields = {"aspect_ratio", "enable_prompt_expansion", "seed", "output_format", "enable_safety_checker"},
        build = function(o)
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                enable_prompt_expansion = o.enable_prompt_expansion,
                seed = o.seed,
                num_images = 1,
                enable_safety_checker = o.enable_safety_checker,
                output_format = o.output_format,
            }
        end,
    },
    {
        id = "gptimage25_sunburst", label = "GPT Image 2.5 Sunburst (OpenAI)", group = "Previous Generation",
        info = "OpenAI's previous high-quality GPT Image 2.5 model with six quality tiers, transparency, and JPEG/WebP compression.",
        endpoint = FAL_ENDPOINTS.gptimage25_sunburst_generate,
        fields = {"aspect_ratio", "quality", "background", "output_format", "output_compression"},
        build = function(o)
            local format = o.output_format
            if o.background == "transparent" and format == "jpeg" then format = "png" end
            local compression = (format == "jpeg" or format == "webp") and o.output_compression or nil
            local quality = ({auto = true, low = true, medium = true, high = true, xhigh = true, max = true})[o.quality] and o.quality or "high"
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto",
                quality = quality,
                background = o.background,
                output_format = format,
                output_compression = compression,
            }
        end,
    },
    {
        id = "gptimage25_flare", label = "GPT Image 2.5 Flare (OpenAI)", group = "Previous Generation",
        info = "OpenAI's previous fast GPT Image 2.5 model with six quality tiers, transparency, and JPEG/WebP compression.",
        endpoint = FAL_ENDPOINTS.gptimage25_flare_generate,
        fields = {"aspect_ratio", "quality", "background", "output_format", "output_compression"},
        build = function(o)
            local format = o.output_format
            if o.background == "transparent" and format == "jpeg" then format = "png" end
            local compression = (format == "jpeg" or format == "webp") and o.output_compression or nil
            local quality = ({auto = true, low = true, medium = true, high = true, xhigh = true, max = true})[o.quality] and o.quality or "high"
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto",
                quality = quality,
                background = o.background,
                output_format = format,
                output_compression = compression,
            }
        end,
    },
    {
        id = "gptimage2", label = "GPT Image 2 (OpenAI)", group = "Previous Generation",
        info = "OpenAI's GPT Image 2 specialist for detail and typography. Quality drives detail and cost; transparent background works with PNG or WebP.",
        endpoint = FAL_ENDPOINTS.gptimage2_generate,
        fields = {"aspect_ratio", "quality", "background", "output_format"},
        build = function(o)
            local format = o.output_format
            if o.background == "transparent" and format == "jpeg" then format = "png" end
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto",
                quality = ({auto = true, low = true, medium = true, high = true})[o.quality] and o.quality or "high",
                background = o.background,
                output_format = format,
            }
        end,
    },
    {
        id = "seedream5", label = "Seedream 5.0 Pro (ByteDance)", group = "Previous Generation",
        info = "ByteDance's previous Seedream flagship for dense compositions and 14 languages.",
        endpoint = FAL_ENDPOINTS.seedream5_generate,
        fields = {"aspect_ratio", "safety_tolerance", "output_format"},
        build = function(o)
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "auto_2K",
                enable_safety_checker = (tonumber(o.safety_tolerance) or 6) <= 2,
                output_format = jpeg_or_png(o.output_format),
            }
        end,
    },
    {
        id = "seedream5lite", label = "Seedream 5.0 Lite (ByteDance)", group = "Previous Generation",
        info = "ByteDance's fast Seedream 5.0 variant with 2K/3K/4K automatic sizing and PNG output.",
        endpoint = FAL_ENDPOINTS.seedream5lite_generate,
        extension = "png",
        fields = {"seedream_lite_image_size", "enable_safety_checker"},
        build = function(o)
            local image_size = GENERATE_SEEDREAM_LITE_IMAGE_SIZES[o.seedream_lite_image_size]
                and o.seedream_lite_image_size or "auto_2K"
            return {
                prompt = o.prompt,
                image_size = image_size,
                num_images = 1,
                max_images = 1,
                enable_safety_checker = o.enable_safety_checker,
            }
        end,
    },
    {
        id = "ideogram_v4", label = "Ideogram V4 Instant (Ideogram)", group = "Previous Generation",
        info = "Ideogram's fast V4 model for typography and layouts, with optional prompt expansion and safety checking.",
        endpoint = FAL_ENDPOINTS.ideogram_v4_generate,
        fields = {"aspect_ratio", "expansion_model", "seed", "output_format", "enable_safety_checker"},
        build = function(o)
            return {
                prompt = o.prompt,
                image_size = GENERATE_IMAGE_SIZE[o.aspect_ratio] or "square_hd",
                expansion_model = o.expansion_model,
                num_images = 1,
                seed = o.seed,
                enable_safety_checker = o.enable_safety_checker,
                output_format = jpeg_or_png(o.output_format),
            }
        end,
    },
    {
        id = "muse", label = "Meta Muse Image (Meta)", group = "Previous Generation",
        info = "Meta's previous image model for faithful instructions and fine detail such as text and plots. Automatic resolution.",
        endpoint = FAL_ENDPOINTS.muse_generate,
        fields = {"aspect_ratio", "output_format"},
        build = function(o)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                output_format = o.output_format,
            }
        end,
    },
    {
        id = "fibo15", label = "Bria Fibo Gen 1.5 (Bria)", group = "Previous Generation",
        info = "Commercially safe generation trained on licensed data, with 1MP/4MP resolution and style presets. Blank seed defaults to 5555.",
        endpoint = FAL_ENDPOINTS.fibo15_generate,
        extension = "",
        fields = {"resolution", "aspect_ratio", "style_preset", "seed"},
        build = function(o)
            return {
                prompt = o.prompt,
                aspect_ratio = o.aspect_ratio,
                resolution = RESOLUTION_RANK[o.resolution] >= RESOLUTION_RANK["2K"] and "4MP" or "1MP",
                style_preset = o.style_preset,
                seed = o.seed or 5555,
            }
        end,
    },
}

-- The values the Generate form can actually offer. Unlike action params, a page
-- POST is not validated by the plugin host, so a hand-crafted request could put
-- anything here — and the builders below hand several of these straight to fal.ai.
-- Anything unrecognised falls back to the form's own default rather than starting
-- a job that can only fail.
local GENERATE_ASPECT_RATIOS = {
    ["1:1"] = true, ["16:9"] = true, ["9:16"] = true, ["4:3"] = true,
    ["3:4"] = true, ["3:2"] = true, ["2:3"] = true,
}
local GENERATE_RESOLUTIONS = {["0.5K"] = true, ["1K"] = true, ["2K"] = true, ["4K"] = true, ["8K"] = true}
local GENERATE_SAFETY = {
    ["1"] = true, ["2"] = true, ["3"] = true,
    ["4"] = true, ["5"] = true, ["6"] = true,
}
local GENERATE_OUTPUT_FORMATS = {jpeg = true, png = true, webp = true}
local GENERATE_QUALITY = {auto = true, very_low = true, low = true, medium = true, high = true, xhigh = true, max = true}
local GENERATE_REASONING_EFFORT = {low = true, medium = true, high = true}
local GENERATE_EXPANSION_MODEL = {None = true, Medium = true}
local GENERATE_STYLE_MATCH = {precise = true, flexible = true}
local GENERATE_ACCELERATION = {none = true, low = true, regular = true, high = true}
local GENERATE_BACKGROUND = {auto = true, transparent = true, opaque = true}
local GENERATE_THINKING = {off = true, minimal = true, medium = true, high = true}
local GENERATE_STYLE_PRESETS = {["No Style"] = true, Photoreal = true}
local GENERATE_FIBO2_STYLES = {
    [""] = true, ["Kodak Film"] = true, ["Hard Flash"] = true,
    ["Hazy Dreamy"] = true, ["Rough Realism"] = true,
}

local function one_of(value, allowed, fallback)
    if value ~= nil and allowed[value] then return value end
    return fallback
end

-- Resolve a submitted model id, falling back to the form's default.
local function generate_model_by_id(id)
    for _, m in ipairs(GENERATE_MODELS) do
        if m.id == id then return m end
    end
    return GENERATE_MODELS[1]
end

local function generate_model_options(selected_id)
    local by_group = {}
    for _, g in ipairs(GENERATE_MODEL_GROUPS) do
        by_group[g] = {}
    end
    for _, m in ipairs(GENERATE_MODELS) do
        local g = m.group or GENERATE_MODEL_GROUPS[1]
        if not by_group[g] then by_group[g] = {} end
        by_group[g][#by_group[g] + 1] = m
    end
    local html = ""
    for _, g in ipairs(GENERATE_MODEL_GROUPS) do
        local list = by_group[g]
        if list and #list > 0 then
            html = html .. '<optgroup label="' .. html_escape(g) .. '">'
            for _, m in ipairs(list) do
                local sel = (selected_id ~= nil and selected_id == m.id) and ' selected' or ''
                html = html .. '<option value="' .. m.id .. '"' .. sel .. '>' .. html_escape(m.label) .. '</option>'
            end
            html = html .. '</optgroup>'
        end
    end
    return html
end

local function generate_model_guide()
    local html = '<details class="text-sm text-gray-600"><summary class="cursor-pointer font-medium">Compare all models</summary><ul class="mt-2 space-y-2">'
    for _, m in ipairs(GENERATE_MODELS) do
        html = html .. '<li><strong>' .. html_escape(m.label) .. ':</strong> '
            .. html_escape(m.info) .. '</li>'
    end
    return html .. '</ul></details>'
end

local function generate_form(selected_model)
    local active_spec = generate_model_by_id(selected_model)
    local fields_map = {}
    local info_map = {}
    for _, m in ipairs(GENERATE_MODELS) do
        fields_map[m.id] = m.fields or {}
        info_map[m.id] = m.info or ""
    end
    local xdata = "{ model: " .. mah.json.encode(active_spec.id)
        .. ", fields: " .. mah.json.encode(fields_map)
        .. ", info: " .. mah.json.encode(info_map)
        .. ", has(f) { const list = this.fields[this.model]; return !list || list.indexOf(f) !== -1; } }"

    return '<form method="POST" class="space-y-4 max-w-lg" x-data="' .. html_escape(xdata) .. '">'
        .. '<div><label class="block font-medium mb-1" for="prompt">Prompt</label>'
        .. '<textarea id="prompt" name="prompt" required class="w-full border rounded p-2" rows="3" '
        .. 'placeholder="Describe the image you want to generate..."></textarea></div>'
        .. '<div><label class="block font-medium mb-1" for="model">Model</label>'
        .. '<select id="model" name="model" x-model="model" class="w-full border rounded p-2">'
        .. generate_model_options(selected_model)
        .. '</select>'
        .. '<div class="mt-2 rounded border border-stone-200 bg-stone-50 p-3 text-sm text-stone-700" role="note" x-text="info[model]">'
        .. html_escape(active_spec.info) .. '</div></div>'
        .. generate_model_guide()
        .. '<div x-show="has(\'resolution\')"><label class="block font-medium mb-1" for="resolution">Resolution</label>'
        .. '<select id="resolution" name="resolution" class="w-full border rounded p-2">'
        .. '<option value="0.5K">0.5K</option>'
        .. '<option value="1K" selected>1K</option>'
        .. '<option value="2K">2K</option>'
        .. '<option value="4K">4K</option>'
        .. '<option value="8K">8K</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Mapped to the nearest tier supported by the selected model (8K on Nano Banana 3 &amp; Kling V4; 1K/2K on MAI 2.7, Grok 2, and Fibo 2.0; 1MP/4MP on Fibo 1.5).</p></div>'
        .. '<div x-show="has(\'seedream_lite_image_size\')"><label class="block font-medium mb-1" for="seedream_lite_image_size">Seedream 5.0 Lite Image Size</label>'
        .. '<select id="seedream_lite_image_size" name="seedream_lite_image_size" class="w-full border rounded p-2">'
        .. '<option value="auto_2K" selected>Auto 2K</option><option value="auto_3K">Auto 3K</option><option value="auto_4K">Auto 4K</option>'
        .. '<option value="square_hd">Square HD</option><option value="square">Square</option>'
        .. '<option value="portrait_4_3">Portrait 4:3</option><option value="portrait_16_9">Portrait 16:9</option>'
        .. '<option value="landscape_4_3">Landscape 4:3</option><option value="landscape_16_9">Landscape 16:9</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Native size control for Seedream 5.0 Lite.</p></div>'
        .. '<div x-show="has(\'aspect_ratio\')"><label class="block font-medium mb-1" for="aspect_ratio">Aspect Ratio</label>'
        .. '<select id="aspect_ratio" name="aspect_ratio" class="w-full border rounded p-2">'
        .. '<option value="1:1" selected>1:1</option>'
        .. '<option value="16:9">16:9</option>'
        .. '<option value="9:16">9:16</option>'
        .. '<option value="4:3">4:3</option>'
        .. '<option value="3:4">3:4</option>'
        .. '<option value="3:2">3:2</option>'
        .. '<option value="2:3">2:3</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Controls output shape. Models that use image-size presets receive the closest matching preset.</p></div>'
        .. '<div x-show="has(\'quality\')"><label class="block font-medium mb-1" for="quality">Quality</label>'
        .. '<select id="quality" name="quality" class="w-full border rounded p-2">'
        .. '<option value="auto">Auto</option><option value="very_low">Very Low</option><option value="low">Low</option><option value="medium">Medium</option><option value="high" selected>High</option>'
        .. '<option value="xhigh">XHigh</option><option value="max">Max</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">GPT Image 2.5/2.6 support auto through max; Ideogram 4.6 supports very low through high; GPT Image 2 supports auto through high; Grok uses low/medium.</p></div>'
        .. '<div x-show="has(\'reasoning_effort\')"><label class="block font-medium mb-1" for="reasoning_effort">Reasoning Effort</label>'
        .. '<select id="reasoning_effort" name="reasoning_effort" class="w-full border rounded p-2">'
        .. '<option value="low">Low</option><option value="medium">Medium</option><option value="high" selected>High</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Controls how much GPT Image 2.6 plans before rendering, independent of Quality.</p></div>'
        .. '<div x-show="has(\'background\')"><label class="block font-medium mb-1" for="background">Background</label>'
        .. '<select id="background" name="background" class="w-full border rounded p-2">'
        .. '<option value="auto" selected>Auto</option><option value="opaque">Opaque</option><option value="transparent">Transparent</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Choose Transparent for an alpha channel (JPEG is automatically switched to PNG when transparent).</p></div>'
        .. '<div x-show="has(\'output_format\')"><label class="block font-medium mb-1" for="output_format">Output Format</label>'
        .. '<select id="output_format" name="output_format" class="w-full border rounded p-2">'
        .. '<option value="jpeg" selected>JPEG (small, no transparency)</option>'
        .. '<option value="png">PNG (lossless / transparency)</option>'
        .. '<option value="webp">WebP (small / transparency)</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Models without WebP support (FLUX 3/3.1, Seedream, Ideogram V4, Krea) map WebP to JPEG.</p></div>'
        .. '<div x-show="has(\'output_compression\')"><label class="block font-medium mb-1" for="output_compression">Output Compression (optional)</label>'
        .. '<input id="output_compression" name="output_compression" type="number" min="0" max="100" step="1" class="w-full border rounded p-2" '
        .. 'placeholder="Model default"><p class="text-xs text-gray-500 mt-1">JPEG/WebP quality from 0 (most compressed) to 100.</p></div>'
        .. '<div x-show="has(\'safety_tolerance\')"><label class="block font-medium mb-1" for="safety_tolerance">Safety Tolerance</label>'
        .. '<select id="safety_tolerance" name="safety_tolerance" class="w-full border rounded p-2">'
        .. '<option value="1">1 (strictest)</option>'
        .. '<option value="2">2</option>'
        .. '<option value="3">3</option>'
        .. '<option value="4">4</option>'
        .. '<option value="5">5</option>'
        .. '<option value="6" selected>6 (most permissive)</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">1 blocks the most content; 6 is most permissive. FLUX 3/3.1 shift this onto their 0-4 scale.</p></div>'
        .. '<div x-show="has(\'enable_safety_checker\')"><label class="block font-medium mb-1" for="enable_safety_checker">Safety Checker</label>'
        .. '<select id="enable_safety_checker" name="enable_safety_checker" class="w-full border rounded p-2">'
        .. '<option value="true" selected>Enabled</option><option value="false">Disabled</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Your fal.ai account may still enforce moderation when disabled.</p></div>'
        .. '<div x-show="has(\'seed\')"><label class="block font-medium mb-1" for="seed">Seed (optional)</label>'
        .. '<input id="seed" name="seed" type="number" step="1" class="w-full border rounded p-2" '
        .. 'placeholder="Model default"><p class="text-xs text-gray-500 mt-1">Reuses the random starting point for reproducible results (Fibo defaults to 5555).</p></div>'
        .. '<div x-show="has(\'thinking_level\')"><label class="block font-medium mb-1" for="thinking_level">Thinking Level</label>'
        .. '<select id="thinking_level" name="thinking_level" class="w-full border rounded p-2">'
        .. '<option value="off">Off</option><option value="minimal">Minimal</option><option value="medium" selected>Medium</option><option value="high">High</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">More thinking can improve complex compositions with extra latency/cost. Nano Banana 3 and 2.1 cannot turn thinking off (Off maps to medium/minimal).</p></div>'
        .. '<div x-show="has(\'system_prompt\')"><label class="block font-medium mb-1" for="system_prompt">System Prompt (optional)</label>'
        .. '<textarea id="system_prompt" name="system_prompt" class="w-full border rounded p-2" rows="2" '
        .. 'placeholder="Persistent style or behavior instruction"></textarea><p class="text-xs text-gray-500 mt-1">Steers the model separately from the image prompt.</p></div>'
        .. '<div x-show="has(\'enable_web_search\')"><label class="inline-flex items-center gap-2"><input type="checkbox" name="enable_web_search" value="true">'
        .. '<span class="font-medium">Enable Web Search</span></label><p class="text-xs text-gray-500 mt-1">Grounds time-sensitive prompts in current web information and may add cost.</p></div>'
        .. '<div x-show="has(\'enable_image_search\')"><label class="inline-flex items-center gap-2"><input type="checkbox" name="enable_image_search" value="true">'
        .. '<span class="font-medium">Enable Image Search</span></label><p class="text-xs text-gray-500 mt-1">Nano Banana 3: enables Google Image Search grounding alongside or instead of web search.</p></div>'
        .. '<div x-show="has(\'negative_prompt\')"><label class="block font-medium mb-1" for="negative_prompt">Negative Prompt (optional)</label>'
        .. '<textarea id="negative_prompt" name="negative_prompt" class="w-full border rounded p-2" rows="2" '
        .. 'placeholder="What should the image avoid?"></textarea><p class="text-xs text-gray-500 mt-1">Up to 500 characters for Qwen Image 3.</p></div>'
        .. '<div x-show="has(\'enable_prompt_expansion\')"><label class="block font-medium mb-1" for="enable_prompt_expansion">Prompt Expansion</label>'
        .. '<select id="enable_prompt_expansion" name="enable_prompt_expansion" class="w-full border rounded p-2">'
        .. '<option value="true" selected>Enabled</option><option value="false">Disabled</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Expands short prompts into richer instructions.</p></div>'
        .. '<div x-show="has(\'expansion_model\')"><label class="block font-medium mb-1" for="expansion_model">Ideogram Expansion Model</label>'
        .. '<select id="expansion_model" name="expansion_model" class="w-full border rounded p-2">'
        .. '<option value="Medium" selected>Medium</option><option value="None">None</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Medium expands prompts for richer detail.</p></div>'
        .. '<div x-show="has(\'fibo2_style\')"><label class="block font-medium mb-1" for="fibo2_style">Style (optional)</label>'
        .. '<select id="fibo2_style" name="fibo2_style" class="w-full border rounded p-2">'
        .. '<option value="" selected>None</option><option value="Kodak Film">Kodak Film</option><option value="Hard Flash">Hard Flash</option>'
        .. '<option value="Hazy Dreamy">Hazy Dreamy</option><option value="Rough Realism">Rough Realism</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Optional visual style preset for Bria Fibo 2.0.</p></div>'
        .. '<div x-show="has(\'style_preset\')"><label class="block font-medium mb-1" for="style_preset">Style Preset</label>'
        .. '<select id="style_preset" name="style_preset" class="w-full border rounded p-2">'
        .. '<option value="No Style" selected>No Style</option><option value="Photoreal">Photoreal</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Bria Fibo Gen 1.5 style preset.</p></div>'
        .. '<div x-show="has(\'style_id\')"><label class="block font-medium mb-1" for="style_id">Recraft Style ID (optional)</label>'
        .. '<input id="style_id" name="style_id" type="text" class="w-full border rounded p-2" '
        .. 'placeholder="Your Recraft style ID"><p class="text-xs text-gray-500 mt-1">Create or obtain a style ID in fal.ai first.</p></div>'
        .. '<div x-show="has(\'recraft_colors\')"><label class="block font-medium mb-1" for="recraft_colors">Recraft Preferred Colors (optional)</label>'
        .. '<input id="recraft_colors" name="recraft_colors" type="text" class="w-full border rounded p-2" '
        .. 'placeholder="#2f80ed, #f2994a"><p class="text-xs text-gray-500 mt-1">Enter one or more six-digit hex colors, separated by commas.</p></div>'
        .. '<div x-show="has(\'recraft_background_color\')"><label class="block font-medium mb-1" for="recraft_background_color">Recraft Background Color (optional)</label>'
        .. '<input id="recraft_background_color" name="recraft_background_color" type="text" class="w-full border rounded p-2" '
        .. 'placeholder="#ffffff"><p class="text-xs text-gray-500 mt-1">Use a six-digit hex color.</p></div>'
        .. '<div x-show="has(\'style_match\')"><label class="block font-medium mb-1" for="style_match">Recraft Style Match (optional)</label>'
        .. '<select id="style_match" name="style_match" class="w-full border rounded p-2">'
        .. '<option value="" selected>No override</option><option value="precise">Precise</option><option value="flexible">Flexible</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Applies when using a style ID or style references.</p></div>'
        .. '<div x-show="has(\'style_reference_urls\')"><label class="block font-medium mb-1" for="style_reference_urls">Style Reference URLs (optional)</label>'
        .. '<textarea id="style_reference_urls" name="style_reference_urls" class="w-full border rounded p-2" rows="2" '
        .. 'placeholder="https://.../style.png, https://.../style-2.png"></textarea><p class="text-xs text-gray-500 mt-1">Recraft V4 Style accepts up to 10; Krea 2 Turbo Style requires 1–3 public image URLs. Separate URLs with commas or spaces.</p></div>'
        .. '<div x-show="has(\'acceleration\')"><label class="block font-medium mb-1" for="acceleration">Acceleration</label>'
        .. '<select id="acceleration" name="acceleration" class="w-full border rounded p-2">'
        .. '<option value="none" selected>None</option><option value="low">Low</option><option value="regular">Regular</option><option value="high">High</option>'
        .. '</select><p class="text-xs text-gray-500 mt-1">Krea 2 Turbo Style speed tier; unsupported levels fall back cleanly.</p></div>'
        .. '<div x-show="has(\'style_scale\')"><label class="block font-medium mb-1" for="style_scale">Krea Style Scale</label>'
        .. '<input id="style_scale" name="style_scale" type="number" min="0" step="0.05" value="1" class="w-full border rounded p-2">'
        .. '<p class="text-xs text-gray-500 mt-1">Higher values follow the reference style more strongly.</p></div>'
        .. '<button type="submit" class="bg-blue-600 text-white px-6 py-2 rounded hover:bg-blue-700">Generate</button>'
        .. '</form>'
end

function init()
    mah.log("info", "[fal.ai] init: registering actions and pages")

    -- Colorize: detail + card
    mah.action({
        id = "colorize",
        label = "Colorize",
        description = "Colorize a black and white image using AI",
        icon = "wand",
        entity = "resource",
        placement = {"detail", "card"},
        async = true,
        filters = { content_types = IMAGE_CONTENT_TYPES },
        params = {
            {name = "model", type = "select", label = "Model", default = "ddcolor",
                options = {"ddcolor", "topaz_colorize"},
                option_labels = {
                    ddcolor = "DDColor — fast photo colorization",
                    topaz_colorize = "Topaz Colorize — archival colorization",
                },
                description = "DDColor is the fast photographic default; Topaz Colorize is a newer professional colorization pass."},
            {name = "model_info_ddcolor", type = "info", label = "DDColor — fast photo colorization",
                description = "Designed for black-and-white photographs. It has no tuning controls and returns a colorized raster image.",
                show_when = {model = "ddcolor"}},
            {name = "model_info_topaz_colorize", type = "info", label = "Topaz Colorize — professional archival color",
                description = "Topaz Labs' current one-click colorization model. It preserves source resolution and lets you choose JPEG or PNG output.",
                show_when = {model = "topaz_colorize"}},
            {name = "topaz_colorize_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "topaz_colorize"}},
            OUTPUT_MODE_PARAM,
        },
        handler = make_handler("colorize"),
    })

    -- Adjust: detail + card
    mah.action({
        id = "adjust",
        label = "Adjust Color & Lighting",
        description = "Correct exposure, lighting, or white balance with Topaz Labs",
        icon = "sun",
        entity = "resource",
        placement = {"detail", "card"},
        async = true,
        filters = { content_types = IMAGE_CONTENT_TYPES },
        params = {
            {name = "model", type = "select", label = "Adjustment", default = "adjust_v2",
                options = {"adjust_v2", "white_balance"},
                option_labels = {
                    adjust_v2 = "Topaz Adjust V2 — exposure & lighting",
                    white_balance = "Topaz White Balance — neutralize color casts",
                },
                description = "Adjust V2 corrects overall exposure and lighting; White Balance removes unwanted color casts."},
            {name = "model_info_adjust_v2", type = "info", label = "Adjust V2 — exposure and lighting",
                description = "One-click professional correction for flat, underexposed, overexposed, or unevenly lit photos. Output keeps source resolution.",
                show_when = {model = "adjust_v2"}},
            {name = "model_info_white_balance", type = "info", label = "White Balance — neutralize color casts",
                description = "Corrects warm/cool or green/magenta casts so neutral areas look neutral. Output keeps source resolution.",
                show_when = {model = "white_balance"}},
            {name = "output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless."},
            OUTPUT_MODE_PARAM,
        },
        handler = make_handler("adjust"),
    })

    -- Upscale: detail + card
    mah.action({
        id = "upscale",
        label = "Upscale",
        description = "Enlarge images with fidelity or creative reconstruction, with model guidance and last-known fal.ai prices.",
        icon = "arrows-expand",
        entity = "resource",
        placement = {"detail", "card"},
        async = true,
        filters = { content_types = IMAGE_CONTENT_TYPES },
        params = {
            {name = "model", type = "select", label = "Model", default = "clarity",
                options = {"topaz", "bria_exact", "bria", "seedvr", "recraft_crisp", "topaz_transparent",
                           "nanobanana3_upsample", "topaz_generative", "topaz_creative",
                           "clarity", "crystal", "creative", "bria_creative", "recraft_creative",
                           "esrgan", "aura_sr"},
                option_labels = {
                    topaz = "Topaz Precision ($0.08 / 24 MP — fidelity-first)",
                    bria_exact = "Bria Upscale Exact ($0.08 / 24 MP — up to 8x, fidelity)",
                    bria = "Bria Increase Resolution ($0.04/img — 2x/4x SwinIR)",
                    seedvr = "SeedVR2 ($0.001/MP — degraded photos & value)",
                    recraft_crisp = "Recraft Crisp ($0.004/img — simple refinement)",
                    topaz_transparent = "Topaz Transparent ($0.08 / 24 MP — fixed 4x PNG)",
                    nanobanana3_upsample = "Nano Banana 3 Upsample (Google — 2K/4K/8K)",
                    topaz_generative = "Topaz Generative ($0.08 / 4–8 MP — Wonder 4 & Redefine)",
                    topaz_creative = "Topaz Creative ($0.08 / 2 MP — Bloom 2)",
                    clarity = "Clarity Upscaler ($0.03/MP — prompt-guided)",
                    crystal = "Crystal Upscaler ($0.016/MP — portraits & faces)",
                    creative = "Creative Upscaler (compute-sec — prompt-guided)",
                    bria_creative = "Bria Creative ($0.04/img — fixed 2x)",
                    recraft_creative = "Recraft Creative ($0.25/img — rich texture)",
                    esrgan = "Real-ESRGAN (compute-sec — photos & anime)",
                    aura_sr = "Aura SR (compute-sec — fast 4x artwork)",
                },
                option_groups = {
                    {label = "Fidelity & Restoration", options = {"topaz", "bria_exact", "bria", "seedvr", "recraft_crisp", "topaz_transparent"}},
                    {label = "Generative & Creative Detail", options = {"nanobanana3_upsample", "topaz_generative", "topaz_creative", "clarity", "crystal", "creative", "bria_creative", "recraft_creative"}},
                    {label = "Fast / Classic Super-Resolution", options = {"esrgan", "aura_sr"}},
                },
                description = "Start with Topaz Precision or Bria Upscale Exact for fidelity, SeedVR2 for degraded photos, ESRGAN for anime, or Nano Banana 3 / Topaz Generative for rebuilt detail. All options run on fal.ai and incur usage charges, including open-weight models."},

            {name = "model_info_clarity", type = "info", label = "Clarity | prompt-guided reconstruction",
                description = with_upscale_price("clarity", "Clarity AI diffusion upscaler for photos and artwork that need added texture. Flexible prompt, resemblance, and creativity controls; higher creativity may change objects or lettering. More inference steps take longer."),
                show_when = {model = "clarity"}},
            {name = "model_info_crystal", type = "info", label = "Crystal | portraits and faces",
                description = with_upscale_price("crystal", "Clarity AI upscaler for photographic texture and facial detail. Start with low creativity for closer resemblance. Even at 0, reconstructed faces and fine features may differ from the source."),
                show_when = {model = "crystal"}},
            {name = "model_info_esrgan", type = "info", label = "ESRGAN | photos and anime",
                description = with_upscale_price("esrgan", "Real-ESRGAN presets are a practical, relatively lightweight choice for modest enlargements, illustration, and line art. Limited creative control; heavy sharpening can produce halos or plastic texture. Face enhancement may change identity."),
                show_when = {model = "esrgan"}},
            {name = "model_info_creative", type = "info", label = "Creative Upscaler | prompt-guided detail",
                description = with_upscale_price("creative", "fal-hosted creative upscaler for artwork and images where reinterpretation is welcome. Prompt, creativity, detail, and shape preservation balance richer texture against resemblance. Avoid strong settings when exact product details or text matter."),
                show_when = {model = "creative"}},
            {name = "model_info_seedvr", type = "info", label = "SeedVR2 | restoration and value",
                description = with_upscale_price("seedvr", "ByteDance restoration model for blurry, compressed, or degraded photos, with inexpensive MP pricing. Reconstructs texture without a prompt; inspect clean sources for unnecessary detail. Factor and target modes control size. Seamless uses a separate, higher-priced endpoint."),
                show_when = {model = "seedvr"}},
            {name = "model_info_bria_exact", type = "info", label = "Bria Upscale Exact | fidelity up to 8x",
                description = with_upscale_price("bria_exact", "Bria's latest content-preserving upscaler. Preserves faces, text, and colors while recovering structure from low-resolution or compressed sources, up to 8x with optional alpha preservation and input-sharpness calibration."),
                show_when = {model = "bria_exact"}},
            {name = "model_info_bria_precision", type = "info", label = "Bria Increase Resolution | content preservation",
                description = with_upscale_price("bria", "Bria SwinIR upscaler for photos, products, and graphics where the original content should remain recognizable. Offers 2x or 4x, up to 8192 x 8192, with alpha and color preservation controls. Less suited to imaginative reconstruction."),
                show_when = {model = "bria"}},
            {name = "model_info_bria", type = "info", label = "Bria Creative | fixed 2x enhancement",
                description = with_upscale_price("bria_creative", "Bria creative upscaler adds texture to photos and artwork with minimal tuning. Fixed 2x, up to 10 MP output; optional alpha preservation. More reconstruction than Bria Increase Resolution, with no prompt or creativity slider on this endpoint."),
                show_when = {model = "bria_creative"}},
            {name = "model_info_recraft_crisp", type = "info", label = "Recraft Crisp | simple detail refinement",
                description = with_upscale_price("recraft_crisp", "Recraft upscaler for sharpening small details and faces with minimal setup and low per-image cost. More conservative than Recraft Creative, but exact text and facial identity still need review. No scale, prompt, or creativity controls. Input is converted to PNG; do not rely on preserved output transparency."),
                show_when = {model = "recraft_crisp"}},
            {name = "model_info_recraft_creative", type = "info", label = "Recraft Creative | richer reconstruction",
                description = with_upscale_price("recraft_creative", "Recraft upscaler for artwork and photos where added texture is desirable. Can change fine details, shapes, and faces; considerably more expensive per image than Crisp. No scale, prompt, or creativity controls. Input is converted to PNG; do not rely on preserved output transparency."),
                show_when = {model = "recraft_creative"}},
            {name = "model_info_nanobanana3_upsample", type = "info", label = "Nano Banana 3 Upsample | Google 2K/4K/8K",
                description = with_upscale_price("nanobanana3_upsample", "Google's generative upsampler that preserves composition and aspect ratio while enhancing fine textures and clarity up to 8K (8K requires at least a 2K-tier source). Check faces and text for generative drift."),
                show_when = {model = "nanobanana3_upsample"}},
            {name = "model_info_topaz", type = "info", label = "Topaz Precision | fidelity-first photo upscale",
                description = with_upscale_price("topaz", "Topaz Labs models for keeping photos close to the original. Standard fits most photos; High Fidelity favors clean detail; Low Resolution targets small sources; CGI handles rendered art; Text Refine targets lettering; Faces targets portraits. Face enhancement can still alter identity."),
                show_when = {model = "topaz"}},
            {name = "model_info_topaz_generative", type = "info", label = "Topaz Generative | rebuild missing detail",
                description = with_upscale_price("topaz_generative", "Topaz Labs Wonder 4/3.5/3 reconstruct photographic detail (Wonder 4 handles face recovery automatically up to 256 MP); Recover/Recovery target tiny sources; Redefine supports prompt guidance. Stronger restoration potential than Precision, with more risk of invented features. Price depends on the selected preset."),
                show_when = {model = "topaz_generative"}},
            {name = "model_info_topaz_creative", type = "info", label = "Topaz Creative | AI artwork and texture",
                description = with_upscale_price("topaz_creative", "Topaz Labs Bloom/Realism models for creative enhancement of AI art and textures. High creativity can substantially change details; color preservation limits palette drift. Small output-MP billing blocks make large enlargements costly."),
                show_when = {model = "topaz_creative"}},
            {name = "model_info_topaz_transparent", type = "info", label = "Topaz Transparent | cutouts and logos",
                description = with_upscale_price("topaz_transparent", "Topaz Labs alpha-preserving upscale for stickers, logos, and cutouts. Always PNG and fixed 4x in each dimension, so output pixel area is 16x the input. No tuning controls; check edges and lettering after enlargement."),
                show_when = {model = "topaz_transparent"}},
            {name = "model_info_aura", type = "info", label = "Aura SR | fast 4x artwork enlargement",
                description = with_upscale_price("aura_sr", "fal-hosted Aura SR GAN for efficient, fixed 4x enlargement, especially generated artwork. Checkpoint v2 reduces artifacts; overlapping tiles reduce seams but roughly double inference time. Weaker on severely degraded inputs than restoration-focused models."),
                show_when = {model = "aura_sr"}},
            {name = "upscale_cost_guide", type = "info", label = "Sizing, cost, and fidelity",
                description = "2x width/height creates 4x as many pixels; 4x creates 16x. MP means one million pixels. Topaz rounds output up to the next billing block; compute-second models depend on billed runtime, not queue wait. Other MP rates use the endpoint's billing definition. Prices are a dated snapshot, not live quotes or measured job charges. Compare at the intended viewing size; plausible new detail is not recovered evidence."},

            -- Clarity
            {name = "clarity_prompt", type = "text", label = "Prompt",
                default = "masterpiece, best quality, highres",
                description = "Positive guidance for the detail the model should reconstruct.",
                show_when = {model = "clarity"}},
            {name = "clarity_negative_prompt", type = "text", label = "Negative Prompt",
                default = "(worst quality, low quality, normal quality:2)",
                description = "Features and artifacts to suppress.",
                show_when = {model = "clarity"}},
            {name = "clarity_upscale_factor", type = "number", label = "Upscale Factor", default = 2,
                min = 1, max = 4, step = 0.25,
                description = "Uniform width/height multiplier; 2 doubles each dimension.",
                show_when = {model = "clarity"}},
            {name = "clarity_creativity", type = "number", label = "Creativity (denoise strength)",
                default = 0.35, min = 0, max = 1, step = 0.05,
                description = "How much new detail may be invented. Lower values stay closer to the source.",
                show_when = {model = "clarity"}},
            {name = "clarity_resemblance", type = "number", label = "Resemblance to Original",
                default = 0.6, min = 0, max = 1, step = 0.05,
                description = "How strongly the output should preserve the original image.",
                show_when = {model = "clarity"}},
            {name = "clarity_guidance_scale", type = "number", label = "Guidance Scale (CFG)",
                default = 4, min = 0, max = 20, step = 0.5,
                description = "Prompt adherence. Too high can introduce harsh or artificial detail.",
                show_when = {model = "clarity"}},
            {name = "clarity_num_inference_steps", type = "number", label = "Inference Steps",
                default = 18, min = 1, max = 60, step = 1,
                description = "More steps may refine detail but take longer; returns diminish at higher values.",
                show_when = {model = "clarity"}},

            -- Crystal portrait controls
            {name = "crystal_scale_factor", type = "number", label = "Scale Factor",
                default = 2, min = 1, max = 4, step = 0.25,
                description = "Uniform width/height multiplier.",
                show_when = {model = "crystal"}},
            {name = "crystal_creativity", type = "number", label = "Creativity (0 = most conservative)",
                default = 0, min = 0, max = 10, step = 0.5,
                description = "0 minimizes creative changes; higher values reconstruct more aggressively. No setting guarantees identical facial detail.",
                show_when = {model = "crystal"}},
            {name = "crystal_output_format", type = "select", label = "Output Format",
                default = "png", options = {"png", "jpg"},
                description = "PNG is lossless; JPG is smaller.",
                show_when = {model = "crystal"}},

            -- ESRGAN
            {name = "esrgan_model", type = "select", label = "ESRGAN Model",
                default = "RealESRGAN_x4plus",
                options = {"RealESRGAN_x4plus", "RealESRGAN_x2plus",
                           "RealESRGAN_x4plus_anime_6B", "RealESRGAN_x4_v3",
                           "RealESRGAN_x4_wdn_v3", "RealESRGAN_x4_anime_v3"},
                description = "x4plus is the photo default; x2plus is gentler; anime variants favor illustration and line art.",
                show_when = {model = "esrgan"}},
            {name = "esrgan_scale", type = "number", label = "Scale",
                default = 4, min = 1, max = 4, step = 1,
                description = "Requested scale multiplier; the selected checkpoint may be optimized for 2x or 4x.",
                show_when = {model = "esrgan"}},
            {name = "esrgan_face", type = "boolean", label = "Face Mode (portraits)",
                default = false,
                description = "Restores faces separately and may change identity. Leave off when resemblance matters more than sharper facial detail.",
                show_when = {model = "esrgan"}},
            {name = "esrgan_output_format", type = "select", label = "Output Format",
                default = "png", options = {"png", "jpeg"},
                description = "PNG is lossless; JPEG is smaller.",
                show_when = {model = "esrgan"}},

            -- Creative Upscaler
            {name = "creative_prompt", type = "text", label = "Prompt (optional, guides creativity)",
                description = "Describe the detail or style the upscaler should add; leave blank for automatic interpretation.",
                show_when = {model = "creative"}},
            {name = "creative_scale", type = "number", label = "Scale",
                default = 2, min = 1, max = 4, step = 0.25,
                description = "Uniform width/height multiplier.",
                show_when = {model = "creative"}},
            {name = "creative_creativity", type = "number", label = "Creativity",
                default = 0.5, min = 0, max = 1, step = 0.05,
                description = "Higher values invent more detail and can depart from the source.",
                show_when = {model = "creative"}},
            {name = "creative_detail", type = "number", label = "Detail",
                default = 1, min = 0, max = 2, step = 0.1,
                description = "Amount of fine texture and micro-detail to add.",
                show_when = {model = "creative"}},
            {name = "creative_shape_preservation", type = "number", label = "Shape Preservation",
                default = 0.25, min = 0, max = 1, step = 0.05,
                description = "Higher values retain the source geometry more strongly.",
                show_when = {model = "creative"}},

            -- SeedVR
            {name = "seedvr_upscale_mode", type = "select", label = "Upscale Mode",
                default = "factor", options = {"factor", "target"},
                description = "factor multiplies source dimensions; target aims for a named output resolution.",
                show_when = {model = "seedvr"}},
            {name = "seedvr_upscale_factor", type = "number", label = "Upscale Factor",
                default = 2, min = 1, max = 4, step = 0.25,
                description = "Uniform multiplier used in factor mode.",
                show_when = {model = "seedvr", seedvr_upscale_mode = "factor"}},
            {name = "seedvr_target_resolution", type = "select", label = "Target Resolution",
                default = "1080p", options = {"720p", "1080p", "1440p", "2160p"},
                description = "Target resolution used in target mode while preserving aspect ratio.",
                show_when = {model = "seedvr", seedvr_upscale_mode = "target"}},
            {name = "seedvr_noise_scale", type = "number", label = "Noise Scale",
                default = 0.1, min = 0, max = 1, step = 0.05,
                description = "Controls variation introduced during restoration; lower values are more conservative.",
                show_when = {model = "seedvr"}},
            {name = "seedvr_output_format", type = "select", label = "Output Format",
                default = "jpg", options = {"jpg", "png", "webp"},
                description = "JPG is smallest; PNG is lossless; WebP balances size and quality.",
                show_when = {model = "seedvr"}},
            {name = "seedvr_seamless", type = "boolean", label = "Seamless Tiling (slower)",
                default = false,
                description = "Use the separate seamless endpoint to reduce tiling seams. Last-known MP rate is 2.5x the regular endpoint; see model cost above.",
                show_when = {model = "seedvr"}},

            -- Bria Upscale Exact
            {name = "bria_exact_upscale_factor", type = "number", label = "Upscale Factor",
                default = 2, min = 1, max = 8, step = 0.25,
                description = "Uniform width/height multiplier from 1x to 8x. Past 4x runs a second pass automatically.",
                show_when = {model = "bria_exact"}},
            {name = "bria_exact_input_sharpness", type = "number", label = "Input Sharpness",
                default = 1, min = 0.1, max = 1, step = 0.05,
                description = "Estimated real sharpness of the input (1 for crisp sources, lower for blurry or upscaled inputs).",
                show_when = {model = "bria_exact"}},
            {name = "bria_exact_preserve_alpha", type = "boolean", label = "Preserve Alpha Channel",
                default = true,
                description = "Reattach the source transparency resized to the output.",
                show_when = {model = "bria_exact"}},
            {name = "bria_exact_output_format", type = "select", label = "Output Format",
                default = "auto", options = {"auto", "png", "jpeg"},
                description = "auto keeps JPEG inputs as JPEG and returns PNG for everything else.",
                show_when = {model = "bria_exact"}},
            {name = "bria_exact_seed", type = "number", label = "Seed (optional)",
                description = "Starting noise seed; seeds differ only in fine detail.",
                show_when = {model = "bria_exact"}},

            -- Nano Banana 3 Upsample
            {name = "nanobanana3_upsample_resolution", type = "select", label = "Target Resolution",
                default = "2K", options = {"2K", "4K", "8K"},
                description = "Target output resolution tier. 8K requires at least a 2K-tier input image.",
                show_when = {model = "nanobanana3_upsample"}},
            {name = "nanobanana3_upsample_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and quality.",
                show_when = {model = "nanobanana3_upsample"}},
            {name = "nanobanana3_upsample_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "4", options = {"1", "2", "3", "4", "5", "6"},
                description = "1 is strictest; 6 is most permissive.",
                show_when = {model = "nanobanana3_upsample"}},

            -- Bria Increase Resolution
            {name = "bria_desired_increase", type = "select", label = "Upscale Factor",
                default = "2", options = {"2", "4"},
                description = "2x or 4x in width and height using the matching SwinIR checkpoint. Maximum output is 8192 x 8192.",
                show_when = {model = "bria"}},
            {name = "bria_output_type", type = "select", label = "Output Format",
                default = "png", options = {"png", "jpeg"},
                description = "PNG supports transparency; JPEG cannot retain an alpha channel.",
                show_when = {model = "bria"}},
            {name = "bria_preserve_color", type = "boolean", label = "Preserve Source Colors",
                default = false,
                description = "Correct the upscaled result's color cast against the source image. Useful for product and brand colors.",
                show_when = {model = "bria"}},
            {name = "bria_precision_preserve_alpha", type = "boolean", label = "Preserve Alpha Channel",
                default = true,
                description = "Reattach the source alpha channel. Applies only to PNG output.",
                show_when = {model = "bria", bria_output_type = "png"}},

            -- Bria Creative
            {name = "bria_preserve_alpha", type = "boolean", label = "Preserve Alpha Channel",
                default = true,
                description = "Keep transparency from PNG/WebP inputs where possible.",
                show_when = {model = "bria_creative"}},

            -- Topaz Precision
            {name = "topaz_model", type = "select", label = "Topaz Model", default = "Standard V2",
                options = {"Standard V2", "High Fidelity V3", "High Fidelity V2",
                           "Low Resolution V2", "CGI", "Text Refine", "Faces"},
                description = "Choose by source: Standard for most photos, High Fidelity for clean detail, Low Resolution for compressed inputs, CGI for graphics, Text Refine for lettering, Faces for portraits.",
                show_when = {model = "topaz"}},
            {name = "topaz_upscale_factor", type = "number", label = "Upscale Factor", default = 2,
                min = 1, max = 4, step = 0.25,
                description = "Uniform width/height multiplier from 1x to 4x.",
                show_when = {model = "topaz"}},
            {name = "topaz_subject_detection", type = "select", label = "Subject Detection", default = "All",
                options = {"All", "Foreground", "Background"},
                description = "Where Topaz should concentrate enhancement.",
                show_when = {model = "topaz"}},
            {name = "topaz_face_enhancement", type = "boolean", label = "Face Enhancement", default = true,
                description = "Detect and restore faces separately.",
                show_when = {model = "topaz"}},
            {name = "topaz_face_enhancement_strength", type = "number", label = "Face Strength",
                default = 0.8, min = 0, max = 1, step = 0.05,
                description = "Amount of face restoration; ignored when Face Enhancement is off.",
                show_when = {model = "topaz", topaz_face_enhancement = true}},
            {name = "topaz_face_enhancement_creativity", type = "number", label = "Face Creativity",
                default = 0, min = 0, max = 1, step = 0.05,
                description = "0 is the most conservative setting; higher values may invent facial detail. Disable Face Enhancement for stricter resemblance.",
                show_when = {model = "topaz", topaz_face_enhancement = true}},
            {name = "topaz_fix_compression", type = "number", label = "Fix Compression (optional)",
                min = 0, max = 1, step = 0.05,
                description = "Removes JPEG/block artifacts; leave blank for model defaults. Not supported by CGI.",
                show_when = {model = "topaz"}},
            {name = "topaz_denoise", type = "number", label = "Denoise (optional)",
                min = 0, max = 1, step = 0.05,
                description = "Noise reduction level; leave blank for the selected model's default.",
                show_when = {model = "topaz"}},
            {name = "topaz_sharpen", type = "number", label = "Sharpen (optional)",
                min = 0, max = 1, step = 0.05,
                description = "Sharpening level; leave blank for the selected model's default.",
                show_when = {model = "topaz"}},
            {name = "topaz_text_refine_strength", type = "number", label = "Enhancement Strength",
                default = 0.5, min = 0.01, max = 1, step = 0.01,
                description = "Text/shape enhancement strength; applies only to Text Refine.",
                show_when = {model = "topaz", topaz_model = "Text Refine"}},
            {name = "topaz_output_format", type = "select", label = "Output Format", default = "jpeg",
                options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "topaz"}},

            -- Topaz Generative
            {name = "topaz_generative_model", type = "select", label = "Topaz Model", default = "Wonder 4",
                options = {"Wonder 4", "Wonder 3.5", "Wonder 3", "Wonder 2", "Wonder", "Recover 3",
                           "Standard MAX", "Redefine", "Recovery V2", "Recovery"},
                description = "Wonder 4 is the latest realism model (auto face recovery, up to 256 MP); Recover/Recovery rebuild tiny sources; Redefine enables prompt controls.",
                show_when = {model = "topaz_generative"}},
            {name = "topaz_generative_upscale_factor", type = "number", label = "Upscale Factor",
                default = 2, min = 1, max = 4, step = 0.25,
                description = "Uniform width/height multiplier.", show_when = {model = "topaz_generative"}},
            {name = "topaz_generative_subject_detection", type = "select", label = "Subject Detection",
                default = "All", options = {"All", "Foreground", "Background"},
                description = "Used by Wonder 3, Recovery, and Recovery V2; other presets ignore it.",
                show_when = {model = "topaz_generative"}},
            {name = "topaz_generative_face_enhancement", type = "boolean", label = "Face Enhancement",
                default = true, description = "Detect and restore faces separately.",
                show_when = {model = "topaz_generative"}},
            {name = "topaz_generative_face_strength", type = "number", label = "Face Strength",
                default = 0.8, min = 0, max = 1, step = 0.05,
                description = "Face restoration strength; ignored when Face Enhancement is off.",
                show_when = {model = "topaz_generative", topaz_generative_face_enhancement = true}},
            {name = "topaz_generative_face_creativity", type = "number", label = "Face Creativity",
                default = 0, min = 0, max = 1, step = 0.05,
                description = "Higher values invent more facial detail and may reduce identity fidelity.",
                show_when = {model = "topaz_generative", topaz_generative_face_enhancement = true}},
            {name = "topaz_generative_prompt", type = "text", label = "Prompt (Redefine)",
                description = "Optional detail/style guidance; applies only to the Redefine preset.",
                show_when = {model = "topaz_generative", topaz_generative_model = "Redefine"}},
            {name = "topaz_generative_autoprompt", type = "boolean", label = "Automatic Prompt (Redefine)",
                default = true, description = "Let Topaz derive a prompt from the image; applies only to Redefine.",
                show_when = {model = "topaz_generative", topaz_generative_model = "Redefine"}},
            {name = "topaz_generative_creativity", type = "number", label = "Creativity (Redefine)",
                default = 3, min = 1, max = 6, step = 1,
                description = "Higher values hallucinate more new detail; applies only to Redefine.",
                show_when = {model = "topaz_generative", topaz_generative_model = "Redefine"}},
            {name = "topaz_generative_texture", type = "number", label = "Texture (Redefine)",
                default = 3, min = 1, max = 5, step = 1,
                description = "Texture detail level; applies only to Redefine.",
                show_when = {model = "topaz_generative", topaz_generative_model = "Redefine"}},
            {name = "topaz_generative_detail", type = "number", label = "Detail (Recovery V2)",
                default = 0.5, min = 0, max = 1, step = 0.05,
                description = "Detail recovery strength; applies only to Recovery V2.",
                show_when = {model = "topaz_generative", topaz_generative_model = "Recovery V2"}},
            {name = "topaz_generative_enhancement_strength", type = "select", label = "Enhancement Strength",
                default = "auto", options = {"auto", "low", "medium", "high"},
                description = "Overall generative enhancement for Wonder 3/3.5. auto lets Topaz configure it from the image.",
                show_when = {model = "topaz_generative", topaz_generative_model = {"Wonder 3", "Wonder 3.5"}}},
            {name = "topaz_generative_denoise", type = "number", label = "Denoise (Redefine)",
                min = 0, max = 1, step = 0.05, description = "Optional denoise override for Redefine.",
                show_when = {model = "topaz_generative", topaz_generative_model = "Redefine"}},
            {name = "topaz_generative_sharpen", type = "number", label = "Sharpen (Redefine)",
                min = 0, max = 1, step = 0.05, description = "Optional sharpen override for Redefine.",
                show_when = {model = "topaz_generative", topaz_generative_model = "Redefine"}},
            {name = "topaz_generative_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"}, description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "topaz_generative"}},

            -- Topaz Creative
            {name = "topaz_creative_model", type = "select", label = "Bloom Model", default = "Bloom 2",
                options = {"Bloom 2", "Bloom", "Bloom Realism"},
                description = "Bloom 2 is newest and most controllable; Bloom Realism biases invented detail toward photography.",
                show_when = {model = "topaz_creative"}},
            {name = "topaz_creative_upscale_factor", type = "number", label = "Upscale Factor",
                default = 2, min = 1, max = 4, step = 0.25, description = "Uniform width/height multiplier.",
                show_when = {model = "topaz_creative"}},
            {name = "topaz_creative_autoprompt", type = "boolean", label = "Automatic Prompt",
                default = true, description = "Let Topaz describe the source before enhancing it. Accepted by every Bloom preset; documented primarily for Bloom 2.",
                show_when = {model = "topaz_creative"}},
            {name = "topaz_creative_color_preservation", type = "boolean", label = "Preserve Colors",
                default = true, description = "Reduce palette drift. Accepted by every Bloom preset; documented primarily for Bloom 2.",
                show_when = {model = "topaz_creative"}},
            {name = "topaz_creative_creativity", type = "number", label = "Creativity",
                default = 4, min = 1, max = 9, step = 1,
                description = "Higher values reinterpret more of the source. Accepted by every Bloom preset; documented primarily for Bloom 2.",
                show_when = {model = "topaz_creative"}},
            {name = "topaz_creative_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"}, description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "topaz_creative"}},

            -- Aura SR: tile-based GAN. v2 checkpoint handles JPEG-degraded inputs better.
            {name = "aura_sr_checkpoint", type = "select", label = "Checkpoint",
                default = "v2", options = {"v1", "v2"},
                description = "v2 is the recommended checkpoint for JPEG-degraded sources; v1 preserves legacy behavior.",
                show_when = {model = "aura_sr"}},
            {name = "aura_sr_upscale_factor", type = "number", label = "Upscale Factor",
                default = 4, min = 1, max = 4, step = 1,
                description = "Uniform width/height multiplier.",
                show_when = {model = "aura_sr"}},
            {name = "aura_sr_overlapping_tiles", type = "boolean", label = "Overlapping Tiles (smoother seams)",
                default = true,
                description = "Blend neighboring tiles to reduce visible boundaries, at some extra work.",
                show_when = {model = "aura_sr"}},

            OUTPUT_MODE_PARAM,
        },
        handler = make_handler("upscale"),
    })

    -- Restore: detail + card
    mah.action({
        id = "restore",
        label = "Restore",
        description = "Restore and enhance old or damaged photos",
        icon = "refresh",
        entity = "resource",
        placement = {"detail", "card"},
        async = true,
        filters = { content_types = IMAGE_CONTENT_TYPES },
        params = {
            {name = "model", type = "select", label = "Model",
                default = "photo_restoration",
                options = {"photo_restoration", "topaz_restore", "topaz_denoise",
                           "codeformer", "nafnet_denoise", "nafnet_deblur"},
                option_labels = {
                    photo_restoration = "Photo Restoration — combined aging, color & scratches (4K)",
                    topaz_restore = "Topaz Restore — Recover 3 & Dust-Scratch V2",
                    topaz_denoise = "Topaz Denoise — high-ISO & night noise",
                    codeformer = "CodeFormer — old portraits & faces",
                    nafnet_denoise = "NAFNet Denoise — JPEG & compression artifacts",
                    nafnet_deblur = "NAFNet Deblur — camera shake & motion blur",
                },
                option_groups = {
                    {label = "General & Archival Restoration", options = {"photo_restoration", "topaz_restore", "topaz_denoise"}},
                    {label = "Targeted Fixes", options = {"codeformer", "nafnet_denoise", "nafnet_deblur"}},
                },
                description = "Choose by defect: combined aging, faces, compression/noise, blur, or Topaz professional restoration."},

            -- Per-model strengths/weaknesses, gated by show_when so only the
            -- selected model's note appears.
            {name = "model_info_photo_restoration", type = "info",
                label = "Photo Restoration — best for combined fixes",
                description = "Strengths: combines scratch removal, color repair, and resolution enhancement in one pass. Best for a generic 'old damaged photo' input; Topaz Restore is the more specialized alternative for detail recovery or film dust/scratches.\n\nWeaknesses: always upscales to 4K and reshapes to one of {1:1, 16:9, 9:16, 4:3, 3:4}. Sources whose ratio doesn't fall on those five (e.g. 3:2, 21:9) snap to the closest one. Aspect ratio mode 'auto' below picks the closest enum to your source's actual dimensions.",
                show_when = {model = "photo_restoration"}},
            {name = "model_info_codeformer", type = "info",
                label = "CodeFormer — best for old portraits and family photos",
                description = "Strengths: face-focused transformer; preserves aspect ratio exactly. Output dimensions = source × upscale_factor.\n\nWeaknesses: only restores faces well — backgrounds get less attention. No explicit scratch removal or color repair (pair with the Colorize action for color-faded sources). For scenes without faces, prefer Topaz Restore or NAFNet Denoise.",
                show_when = {model = "codeformer"}},
            {name = "model_info_nafnet_denoise", type = "info",
                label = "NAFNet Denoise — best for JPEG / compression artifacts",
                description = "Strengths: targets ISO noise and compression artifacts (JPEG blockiness, ringing, color banding from heavy recompression — e.g. WhatsApp / Instagram screenshots). Pure restoration: no upscale, preserves resolution and aspect ratio exactly.\n\nWeaknesses: doesn't increase resolution — pair with an Upscale action (DRCT or Aura SR v2 are both degradation-aware) if you also need to scale up. Doesn't restore faces specifically (use CodeFormer for that).",
                show_when = {model = "nafnet_denoise"}},
            {name = "model_info_nafnet_deblur", type = "info",
                label = "NAFNet Deblur — best for camera shake and motion blur",
                description = "Strengths: companion to NAFNet Denoise; targets motion blur and out-of-focus softness. Preserves resolution and aspect ratio.\n\nWeaknesses: doesn't address compression artifacts (use NAFNet Denoise for that) or upscale. Run denoise first, then deblur, when both problems are present.",
                show_when = {model = "nafnet_deblur"}},
            {name = "model_info_topaz_restore", type = "info",
                label = "Topaz Restore — old, damaged, or severely degraded photos",
                description = "Recover 3 generatively rebuilds natural detail; Dust-Scratch V2 removes film dust and scratches while staying closer to the source. Output keeps source resolution.",
                show_when = {model = "topaz_restore"}},
            {name = "model_info_topaz_denoise", type = "info",
                label = "Topaz Denoise — high-ISO and night photography",
                description = "Normal, Strong, and Extreme remove progressively more noise; Denoise Max adds generative detail recovery. Output keeps source resolution.",
                show_when = {model = "topaz_denoise"}},

            -- photo_restoration (image-apps-v2): full restoration in one pass.
            -- Always reshapes the output to a 4K image with one of 5 aspect
            -- ratio enums; the "auto" option matches source dims to the closest
            -- enum so the aspect ratio is preserved.
            {name = "fix_colors", type = "boolean", label = "Fix Colors", default = true,
                description = "Correct faded or shifted color in the old photograph.",
                show_when = {model = "photo_restoration"}},
            {name = "remove_scratches", type = "boolean", label = "Remove Scratches", default = true,
                description = "Detect and repair visible scratches and surface damage.",
                show_when = {model = "photo_restoration"}},
            {name = "enhance_resolution", type = "boolean", label = "Enhance Resolution", default = true,
                description = "Enable the model's resolution enhancement; this endpoint still returns a 4K-shaped result when disabled.",
                show_when = {model = "photo_restoration"}},
            {name = "aspect_ratio", type = "select", label = "Output Aspect Ratio",
                default = "auto",
                options = {"auto", "1:1", "16:9", "9:16", "4:3", "3:4"},
                description = "auto chooses the closest supported ratio to the source. Other ratios are not accepted by this endpoint.",
                show_when = {model = "photo_restoration"}},

            -- CodeFormer: face-focused restoration. Preserves aspect ratio
            -- exactly (output dims = input × upscale_factor).
            {name = "codeformer_fidelity", type = "number", label = "Fidelity (identity vs. quality)",
                default = 0.5, min = 0, max = 1, step = 0.05,
                description = "Higher preserves facial identity; lower allows stronger cleanup and reconstruction.",
                show_when = {model = "codeformer"}},
            {name = "codeformer_upscale_factor", type = "number", label = "Upscale Factor",
                default = 2, min = 1, max = 4, step = 1,
                description = "Uniform output scale; aspect ratio is preserved.",
                show_when = {model = "codeformer"}},
            {name = "codeformer_face_upscale", type = "boolean", label = "Upscale Faces", default = true,
                description = "Apply the face-specific upsampler after restoration.",
                show_when = {model = "codeformer"}},
            {name = "codeformer_aligned", type = "boolean", label = "Faces Pre-Aligned", default = false,
                description = "Enable only when the input is already a cropped, aligned face; otherwise detection is skipped incorrectly.",
                show_when = {model = "codeformer"}},
            {name = "codeformer_only_center_face", type = "boolean", label = "Only Center Face", default = false,
                description = "Restore only the central face instead of every detected face.",
                show_when = {model = "codeformer"}},


            -- NAFNet (denoise + deblur share the same `seed` param). Both are
            -- pure restoration: no upscale, aspect ratio preserved exactly.
            {name = "nafnet_seed", type = "number", label = "Seed (optional, for reproducibility)",
                description = "Reuse a random seed to make repeated runs more comparable.",
                show_when = {model = {"nafnet_denoise", "nafnet_deblur"}}},

            {name = "topaz_restore_model", type = "select", label = "Restore Model",
                default = "Recover 3", options = {"Recover 3", "Dust-Scratch V2"},
                description = "Recover 3 rebuilds missing natural detail; Dust-Scratch V2 targets film dust and scratches with less invention.",
                show_when = {model = "topaz_restore"}},
            {name = "topaz_restore_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.", show_when = {model = "topaz_restore"}},
            {name = "topaz_denoise_model", type = "select", label = "Denoise Model",
                default = "Normal", options = {"Normal", "Strong", "Extreme", "Denoise Max"},
                description = "Normal/Strong/Extreme increase removal strength; Denoise Max generatively recovers detail after heavy denoising.",
                show_when = {model = "topaz_denoise"}},
            {name = "topaz_denoise_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.", show_when = {model = "topaz_denoise"}},

            OUTPUT_MODE_PARAM,
        },
        handler = make_handler("restore"),
    })

    -- AI Edit: detail only
    mah.action({
        id = "edit",
        label = "AI Edit",
        description = "Edit image using AI with a text prompt",
        icon = "pencil",
        entity = "resource",
        placement = {"detail"},
        async = true,
        filters = { content_types = IMAGE_CONTENT_TYPES },
        params = {
            {name = "prompt", type = "text", label = "Edit Prompt", required = true,
                description = "Describe the change precisely, including what must stay unchanged."},
            {name = "model", type = "select", label = "Model", default = "flux31_fast",
                options = {"nanobanana3", "flux31", "flux31_fast",
                           "gptimage26_sunburst", "gptimage26_flare",
                           "seedream55", "muse2", "ideogram_v46",
                           "mai27", "mai27_flash", "fibo2", "minimax_h3", "kling4",
                           "flux3", "flux3klein", "krea3", "qwen3", "grok2",
                           "nanobanana21", "nanobanana2", "nanobananapro", "nanobanana_lite",
                           "gptimage25_sunburst", "gptimage25_flare", "gptimage2",
                           "seedream5", "seedream5lite", "ideogram_v4", "muse", "fibo15",
                           "flux2", "flux2pro", "flux2max", "flux2flash", "flux2flex", "flux1dev"},
                option_labels = {
                    nanobanana3 = "Nano Banana 3 (Google — up to 8K, transparency, masks)",
                    flux31 = "FLUX 3.1 (BFL — 1K–4K, 10 refs)",
                    flux31_fast = "FLUX 3.1 Fast (BFL — fast 1K–4K, 10 refs)",
                    gptimage26_sunburst = "GPT Image 2.6 Sunburst (OpenAI — highest quality, 16 refs)",
                    gptimage26_flare = "GPT Image 2.6 Flare (OpenAI — fast, 16 refs)",
                    seedream55 = "Seedream 5.5 (ByteDance — transparency, 10 refs)",
                    muse2 = "Muse Image 2 (Meta — custom ratio, 10 refs)",
                    ideogram_v46 = "Ideogram 4.6 (Ideogram — precise edit & masks, 5 refs)",
                    mai27 = "MAI-Image-2.7 (Microsoft — 1K/2K, transparency, 5 refs)",
                    mai27_flash = "MAI-Image-2.7 Flash (Microsoft — fast, 5 refs)",
                    fibo2 = "Bria Fibo 2.0 (Bria — licensed data, masks, 4 refs)",
                    minimax_h3 = "MiniMax H3 Image (MiniMax — up to 20 MP, 16 refs)",
                    kling4 = "Kling Image V4 (Kling — 2K/4K/8K)",
                    flux3 = "FLUX 3 (BFL — 10 refs)",
                    flux3klein = "FLUX.3 Klein (BFL — open-weights, fast, 10 refs)",
                    krea3 = "Krea 3 (Krea — berry/jam, 8 refs)",
                    qwen3 = "Qwen Image 3 (Alibaba — negative prompt, 3 refs)",
                    grok2 = "Grok Imagine 2.0 (xAI — 3 refs)",
                    nanobanana21 = "Nano Banana 2.1 (Google — 14 refs)",
                    nanobanana2 = "Nano Banana 2 (Google — 0.5K–4K)",
                    nanobananapro = "Nano Banana Pro (Google — 1K–4K)",
                    nanobanana_lite = "Nano Banana Lite (Google — sub-2s)",
                    gptimage25_sunburst = "GPT Image 2.5 Sunburst (OpenAI — 16 refs)",
                    gptimage25_flare = "GPT Image 2.5 Flare (OpenAI — 16 refs)",
                    gptimage2 = "GPT Image 2 (OpenAI — 16 refs)",
                    seedream5 = "Seedream 5.0 Pro (ByteDance — 10 refs)",
                    seedream5lite = "Seedream 5.0 Lite (ByteDance — 10 refs)",
                    ideogram_v4 = "Ideogram V4 (Ideogram — single image)",
                    muse = "Meta Muse (Meta — 10 refs)",
                    fibo15 = "Bria Fibo Edit 1.5 (Bria — 4 refs)",
                    flux2 = "FLUX.2 Turbo (BFL — 4 refs)",
                    flux2pro = "FLUX.2 Pro (BFL)",
                    flux2max = "FLUX.2 Max (BFL)",
                    flux2flash = "FLUX.2 Flash (BFL — 4 refs)",
                    flux2flex = "FLUX.2 Flex (BFL — CFG & steps)",
                    flux1dev = "FLUX.1 Dev (BFL — single image + strength dial)",
                },
                option_groups = {
                    {label = "Latest Flagships", options = {"nanobanana3", "flux31", "flux31_fast", "gptimage26_sunburst", "gptimage26_flare", "seedream55", "muse2", "ideogram_v46", "mai27", "mai27_flash", "fibo2", "minimax_h3", "kling4"}},
                    {label = "Specialists & Open Weights", options = {"flux3klein", "krea3", "qwen3", "grok2", "nanobanana_lite", "flux1dev"}},
                    {label = "Previous Generation", options = {"flux3", "nanobanana21", "nanobanana2", "nanobananapro", "gptimage25_sunburst", "gptimage25_flare", "gptimage2", "seedream5", "seedream5lite", "ideogram_v4", "muse", "fibo15", "flux2", "flux2pro", "flux2max", "flux2flash", "flux2flex"}},
                },
                description = "Choose by quality, speed, reference-image support, masks, transparency, typography, or commercial provenance."},

            {name = "model_info_nanobanana3", type = "info", label = "Nano Banana 3 — Google's latest flagship editor",
                description = "Up to 14 references, 1K-8K output, transparent backgrounds, optional PNG mask, minimal/medium/high thinking, system prompt, and web & image search grounding.",
                show_when = {model = "nanobanana3"}},
            {name = "model_info_flux31", type = "info", label = "FLUX 3.1 — Black Forest Labs' latest flagship editor",
                description = "Up to 10 reference images with 1K-4K output, optional prompt expansion, and a five-level safety tolerance. No seed control.",
                show_when = {model = "flux31"}},
            {name = "model_info_flux31_fast", type = "info", label = "FLUX 3.1 Fast — fast default multi-reference editor",
                description = "Black Forest Labs' fast, low-cost FLUX 3.1 editor with up to 10 references, 1K-4K output, optional prompt expansion, and a five-level safety tolerance.",
                show_when = {model = "flux31_fast"}},
            {name = "model_info_gptimage26_sunburst", type = "info", label = "GPT Image 2.6 Sunburst — latest high-quality OpenAI editor",
                description = "Up to 16 reference images, mask URL, six quality tiers, independent reasoning effort, transparency, output compression, and safety checking.",
                show_when = {model = "gptimage26_sunburst"}},
            {name = "model_info_gptimage26_flare", type = "info", label = "GPT Image 2.6 Flare — latest fast OpenAI editor",
                description = "Fast GPT Image 2.6 editor with the same 16-reference, mask, quality, reasoning effort, transparency, compression, and safety controls as Sunburst.",
                show_when = {model = "gptimage26_flare"}},
            {name = "model_info_seedream55", type = "info", label = "Seedream 5.5 — ByteDance's latest flagship editor",
                description = "Up to 10 references, auto 1K/1.5K/2K or fixed sizes, optional transparent PNG background, and built-in safety checking.",
                show_when = {model = "seedream55"}},
            {name = "model_info_muse2", type = "info", label = "Muse Image 2 — Meta's latest precise editor",
                description = "Up to 10 reference images, flexible aspect ratios, and fast low-cost JPEG/PNG/WebP output strong on text and fine detail.",
                show_when = {model = "muse2"}},
            {name = "model_info_ideogram_v46", type = "info", label = "Ideogram 4.6 — typography & high-precision editing",
                description = "Primary source plus up to 4 extra references (3 with mask), regular or high edit precision (unchanged-pixel restoration), four quality tiers, transparency, and mask support.",
                show_when = {model = "ideogram_v46"}},
            {name = "model_info_mai27", type = "info", label = "MAI-Image-2.7 — Microsoft's latest editor",
                description = "Up to 5 reference images, 1K/2K presets, opaque or transparent backgrounds, and JPEG/PNG/WebP output.",
                show_when = {model = "mai27"}},
            {name = "model_info_mai27_flash", type = "info", label = "MAI-Image-2.7 Flash — fast Microsoft editor",
                description = "Faster, lower-cost MAI-Image-2.7 variant with the same 5-reference, 1K/2K, transparency, and format controls.",
                show_when = {model = "mai27_flash"}},
            {name = "model_info_fibo2", type = "info", label = "Bria Fibo 2.0 — licensed-data editing with masks",
                description = "Trained on licensed data; accepts 1-4 ordered references (refer to them as <image_1> etc.), optional mask URL, aspect ratio, and deterministic seed.",
                show_when = {model = "fibo2"}},
            {name = "model_info_minimax_h3", type = "info", label = "MiniMax H3 Image — up to 20 MP multi-image editing",
                description = "Transforms and combines up to 16 reference images with auto or preset sizes and JPEG/PNG/WebP output.",
                show_when = {model = "minimax_h3"}},
            {name = "model_info_kling4", type = "info", label = "Kling Image V4 — native 2K/4K/8K editing",
                description = "Multi-reference image-to-image editing with native 2K, 4K, and 8K resolution tiers.",
                show_when = {model = "kling4"}},
            {name = "model_info_flux2", type = "info", label = "FLUX.2 Turbo — fast multi-reference editing",
                description = "Fast default with up to 4 reference images, prompt expansion, CFG, seed, and WebP support. Best for quick general edits.",
                show_when = {model = "flux2"}},
            {name = "model_info_flux2pro", type = "info", label = "FLUX.2 Pro — premium photorealism",
                description = "Quality-focused FLUX editor with automatic sizing, seed, and a five-level safety tolerance. It supports JPEG/PNG but not WebP.",
                show_when = {model = "flux2pro"}},
            {name = "model_info_flux2max", type = "info", label = "FLUX.2 Max — highest-quality FLUX editing",
                description = "The current maximum-quality FLUX editor with multi-image references, automatic sizing, seed, safety tolerance, and JPEG/PNG output.",
                show_when = {model = "flux2max"}},
            {name = "model_info_flux2flash", type = "info", label = "FLUX.2 Flash — fast multi-reference editing",
                description = "A faster FLUX.2 editor with up to 4 reference images, CFG, prompt expansion, seed, and JPEG/PNG/WebP output.",
                show_when = {model = "flux2flash"}},
            {name = "model_info_flux2flex", type = "info", label = "FLUX.2 Flex — controllable FLUX editing",
                description = "A configurable FLUX.2 editor with CFG, inference-step control, seed, safety tolerance, and automatic sizing.",
                show_when = {model = "flux2flex"}},
            {name = "model_info_nanobanana2", type = "info", label = "Nano Banana 2 — reasoning and current-world edits",
                description = "Google's flexible editor with 0.5K-4K output, optional thinking, web search, system instruction, and multiple references.",
                show_when = {model = "nanobanana2"}},
            {name = "model_info_nanobananapro", type = "info", label = "Nano Banana Pro — high-fidelity composition",
                description = "Strong for complex composition and typography at 1K-4K. Supports web search and a system instruction, but no thinking-level control.",
                show_when = {model = "nanobananapro"}},
            {name = "model_info_nanobanana_lite", type = "info", label = "Nano Banana Lite — speed and cost",
                description = "Sub-2-second target latency for iterative local edits. Supports optional thinking and system instruction, with automatic resolution.",
                show_when = {model = "nanobanana_lite"}},
            {name = "model_info_gptimage2", type = "info", label = "GPT Image 2 — typography and fine detail",
                description = "OpenAI's detailed editor, especially useful for rendered text. Quality drives both detail and cost; background can be transparent with PNG/WebP.",
                show_when = {model = "gptimage2"}},
            {name = "model_info_gptimage25_flare", type = "info", label = "GPT Image 2.5 Flare — latest fast OpenAI editing",
                description = "Supports up to 16 reference images, masks, automatic or preset sizing, six quality tiers, transparency, and output compression.",
                show_when = {model = "gptimage25_flare"}},
            {name = "model_info_gptimage25_sunburst", type = "info", label = "GPT Image 2.5 Sunburst — latest high-quality OpenAI editing",
                description = "The high-quality GPT Image 2.5 editor with the same mask, multi-reference, sizing, quality, transparency, and compression controls as Flare.",
                show_when = {model = "gptimage25_sunburst"}},
            {name = "model_info_qwen3", type = "info", label = "Qwen Image 3 — prompt expansion and negative prompts",
                description = "Alibaba's current editor supports up to 3 reference images, negative prompts, prompt expansion, explicit safety checking, and flexible image-size presets.",
                show_when = {model = "qwen3"}},
            {name = "model_info_ideogram_v4", type = "info", label = "Ideogram V4 — typography-focused image editing",
                description = "Restyles one source image while preserving its core structure. Supports prompt expansion, rendering speed, acceleration, strength, sizing, and safety controls.",
                show_when = {model = "ideogram_v4"}},
            {name = "model_info_seedream5lite", type = "info", label = "Seedream 5.0 Lite — fast multi-image editing",
                description = "ByteDance's faster Seedream 5.0 editor supports up to 10 references, auto 2K/3K/4K sizing, and a built-in safety checker. Output is PNG.",
                show_when = {model = "seedream5lite"}},
            {name = "model_info_seedream5", type = "info", label = "Seedream 5.0 Pro — region-precise editing",
                description = "Changes one element while preserving the rest of the frame, with up to 10 references and source-ratio-preserving auto sizes.",
                show_when = {model = "seedream5"}},
            {name = "model_info_grok2", type = "info", label = "Grok Imagine 2.0 — aesthetic multi-image edits",
                description = "Supports up to 3 references, 1K/2K output, and low/medium quality. Auto aspect preserves the first input's ratio.",
                show_when = {model = "grok2"}},
            {name = "model_info_muse", type = "info", label = "Meta Muse — precise, coherent edits",
                description = "Meta's newest editor changes only what is requested, composes up to 10 references, and is strong at fine details such as text and plots.",
                show_when = {model = "muse"}},
            {name = "model_info_fibo15", type = "info", label = "Bria Fibo Edit 1.5 — commercially safe composites",
                description = "Trained for licensed-data workflows, complex object/character combinations, virtual try-on, backgrounds, and style transfer with up to 4 ordered references.",
                show_when = {model = "fibo15"}},
            {name = "model_info_flux1dev", type = "info", label = "FLUX.1 Dev — single-image strength control",
                description = "Older but useful when you need a direct source-strength dial. Accepts only the trigger image; no additional references.",
                show_when = {model = "flux1dev"}},

            -- Nano Banana 3 Edit
            {name = "nanobanana3_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "21:9", "16:9", "3:2", "4:3", "5:4", "1:1",
                           "4:5", "3:4", "2:3", "9:16", "4:1", "1:4", "8:1", "1:8"},
                description = "auto lets Nano Banana 3 match the references; extreme strip ratios are supported.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_resolution", type = "select", label = "Resolution",
                default = "1K", options = {"1K", "2K", "4K", "8K"},
                description = "Output tier by pixel area (8K scales significantly in cost and time).",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_background", type = "select", label = "Background",
                default = "auto", options = {"auto", "transparent", "opaque"},
                description = "transparent returns an alpha channel (JPEG is automatically switched to PNG).",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "PNG or WebP for transparency; JPEG is smallest.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "4", options = {"1", "2", "3", "4", "5", "6"},
                description = "1 blocks the most content; 6 is most permissive.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_thinking_level", type = "select", label = "Thinking Level",
                default = "medium", options = {"minimal", "medium", "high"},
                description = "Higher levels improve complex compositions with extra latency and token usage.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_mask_url", type = "text", label = "Mask URL (optional)",
                description = "Lossless binary PNG mask matching the first reference's dimensions (white edits, black keeps).",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_system_prompt", type = "text", label = "System Prompt (optional)",
                description = "Persistent style or persona instruction, separate from the edit prompt.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_seed", type = "number", label = "Seed (optional)",
                description = "Reuse the random starting point for more comparable results.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_enable_web_search", type = "boolean", label = "Enable Web Search",
                default = false, description = "Ground time-sensitive edits in current web information; may add cost.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_enable_image_search", type = "boolean", label = "Enable Image Search",
                default = false, description = "Enable Google Image Search grounding alongside or instead of web search.",
                show_when = {model = "nanobanana3"}},
            {name = "nanobanana3_limit_generations", type = "boolean", label = "Limit Prompt-Requested Generations",
                default = true, description = "Ignore instructions asking for multiple images so this single-result action stays predictable.",
                show_when = {model = "nanobanana3"}},

            -- FLUX 3.1 / FLUX 3.1 Fast Edit
            {name = "flux31_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "21:9", "2:1", "16:9", "3:2", "7:5", "4:3", "5:4", "1:1",
                           "4:5", "3:4", "5:7", "2:3", "9:16", "1:2"},
                description = "auto follows the first reference image; fixed values reshape the result.",
                show_when = {model = {"flux31", "flux31_fast"}}},
            {name = "flux31_resolution", type = "select", label = "Resolution",
                default = "1k", options = {"1k", "2k", "4k"},
                description = "Output resolution tier. Higher tiers cost more and take longer.",
                show_when = {model = {"flux31", "flux31_fast"}}},
            {name = "flux31_enable_prompt_expansion", type = "boolean", label = "Expand Prompt",
                default = false, description = "Expand the prompt while preserving intent and reference roles.",
                show_when = {model = {"flux31", "flux31_fast"}}},
            {name = "flux31_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "2", options = {"0", "1", "2", "3", "4"},
                description = "0 is strictest; 4 is most permissive.",
                show_when = {model = {"flux31", "flux31_fast"}}},
            {name = "flux31_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = {"flux31", "flux31_fast"}}},

            -- GPT Image 2.6 Flare / Sunburst Edit
            {name = "gptimage26_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto lets the model infer size from references; presets force a specific shape.",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},
            {name = "gptimage26_quality", type = "select", label = "Quality",
                default = "high", options = {"auto", "low", "medium", "high", "xhigh", "max"},
                description = "Rendering quality tier; higher tiers increase detail and token usage.",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},
            {name = "gptimage26_reasoning_effort", type = "select", label = "Reasoning Effort",
                default = "high", options = {"low", "medium", "high"},
                description = "How much the model plans before rendering, independent of Quality.",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},
            {name = "gptimage26_background", type = "select", label = "Background",
                default = "auto", options = {"auto", "transparent", "opaque"},
                description = "transparent requires PNG or WebP (JPEG switches to PNG automatically).",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},
            {name = "gptimage26_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "PNG or WebP for transparency; JPEG is smaller and opaque.",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},
            {name = "gptimage26_output_compression", type = "number", label = "Output Compression (optional)",
                min = 0, max = 100, step = 1,
                description = "JPEG/WebP compression quality from 0 to 100. Leave blank for default.",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},
            {name = "gptimage26_mask_url", type = "text", label = "Mask URL (optional)",
                description = "White marks regions to edit and black marks regions to keep.",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},
            {name = "gptimage26_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = {"gptimage26_flare", "gptimage26_sunburst"}}},

            -- Seedream 5.5 Edit
            {name = "seedream55_image_size", type = "select", label = "Image Size",
                default = "auto_2K",
                options = {"auto_2K", "auto_1.5K", "auto_1K", "square_hd", "square",
                           "portrait_4_3", "portrait_16_9", "landscape_4_3", "landscape_16_9"},
                description = "auto_1K/1.5K/2K preserve the source aspect ratio; fixed presets reshape.",
                show_when = {model = "seedream55"}},
            {name = "seedream55_background", type = "select", label = "Background",
                default = "auto", options = {"auto", "opaque", "transparent"},
                description = "transparent returns an RGBA PNG image.",
                show_when = {model = "seedream55"}},
            {name = "seedream55_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png"},
                description = "PNG supports transparency; JPEG is smaller.",
                show_when = {model = "seedream55"}},
            {name = "seedream55_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "seedream55"}},

            -- Meta Muse Image 2 Edit
            {name = "muse2_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "21:9", "16:9", "4:3", "3:2", "5:4", "1:1", "4:5", "2:3", "3:4", "9:16", "9:21"},
                description = "auto lets Muse Image 2 choose dimensions from the references.",
                show_when = {model = "muse2"}},
            {name = "muse2_output_format", type = "select", label = "Output Format",
                default = "webp", options = {"jpeg", "png", "webp"},
                description = "WebP is Muse's compact default; PNG is lossless; JPEG is widely compatible.",
                show_when = {model = "muse2"}},

            -- Ideogram 4.6 Edit
            {name = "ideogram_v46_edit_precision", type = "select", label = "Edit Precision",
                default = "regular", options = {"regular", "high"},
                description = "regular allows reshaping and transparent backgrounds; high restores unchanged source pixels precisely.",
                show_when = {model = "ideogram_v46"}},
            {name = "ideogram_v46_quality", type = "select", label = "Quality",
                default = "medium", options = {"very_low", "low", "medium", "high"},
                description = "Detail and cost tier (from very_low to high).",
                show_when = {model = "ideogram_v46"}},
            {name = "ideogram_v46_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto preserves source geometry; presets apply only to unmasked regular edits.",
                show_when = {model = "ideogram_v46", ideogram_v46_edit_precision = "regular"}},
            {name = "ideogram_v46_background", type = "select", label = "Background",
                default = "auto", options = {"auto", "transparent", "opaque"},
                description = "Regular edits only. transparent returns an alpha channel.",
                show_when = {model = "ideogram_v46", ideogram_v46_edit_precision = "regular"}},
            {name = "ideogram_v46_mask_url", type = "text", label = "Mask URL (optional)",
                description = "Mask matching source dimensions: black edits, white preserves (Note: inverted vs GPT/Nano Banana).",
                show_when = {model = "ideogram_v46"}},
            {name = "ideogram_v46_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.",
                show_when = {model = "ideogram_v46"}},
            {name = "ideogram_v46_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "ideogram_v46"}},

            -- Microsoft MAI-Image-2.7 / Flash Edit
            {name = "mai27_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "portrait_4_3", "landscape_4_3",
                           "portrait_3_2", "landscape_3_2", "portrait_16_9", "landscape_16_9"},
                description = "auto matches a size close to the input; presets force a shape.",
                show_when = {model = {"mai27", "mai27_flash"}}},
            {name = "mai27_resolution", type = "select", label = "Resolution",
                default = "1K", options = {"1K", "2K"},
                description = "1K (~1 MP) or 2K (each side doubled) for preset image sizes.",
                show_when = {model = {"mai27", "mai27_flash"}}},
            {name = "mai27_background", type = "select", label = "Background",
                default = "opaque", options = {"opaque", "transparent"},
                description = "transparent requires PNG or WebP (JPEG switches to PNG automatically).",
                show_when = {model = {"mai27", "mai27_flash"}}},
            {name = "mai27_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "PNG or WebP for transparency; JPEG is smaller.",
                show_when = {model = {"mai27", "mai27_flash"}}},

            -- Bria Fibo 2.0 Edit
            {name = "fibo2_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9", "9:21"},
                description = "auto keeps the first reference's aspect ratio.",
                show_when = {model = "fibo2"}},
            {name = "fibo2_mask_url", type = "text", label = "Mask URL (optional)",
                description = "White marks regions to edit, black preserves the rest.",
                show_when = {model = "fibo2"}},
            {name = "fibo2_seed", type = "number", label = "Seed",
                default = 5555, description = "Reuse the same seed and references for reproducible edits.",
                show_when = {model = "fibo2"}},

            -- MiniMax H3 Image Edit
            {name = "minimax_h3_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto infers output dimensions; presets force a shape.",
                show_when = {model = "minimax_h3"}},
            {name = "minimax_h3_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and quality.",
                show_when = {model = "minimax_h3"}},

            -- Kling Image V4 Edit
            {name = "kling4_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "16:9", "9:16", "1:1", "4:3", "3:4", "3:2", "2:3", "21:9"},
                description = "auto follows the reference image; fixed values reshape the output.",
                show_when = {model = "kling4"}},
            {name = "kling4_resolution", type = "select", label = "Resolution",
                default = "2K", options = {"2K", "4K", "8K"},
                description = "Target resolution tier (2K, 4K, or 8K).",
                show_when = {model = "kling4"}},

            -- Flux 2 Turbo
            {name = "flux2_image_size", type = "select", label = "Image Size",
                default = "square_hd",
                options = {"square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "Output shape/size preset. square_hd is the high-resolution square preset.",
                show_when = {model = "flux2"}},
            {name = "flux2_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "flux2"}},
            {name = "flux2_guidance_scale", type = "number", label = "Guidance Scale (CFG)",
                default = 2.5, min = 0, max = 20, step = 0.5,
                description = "How strongly the output follows the prompt. Very high values can look harsh or over-constrained.",
                show_when = {model = "flux2"}},
            {name = "flux2_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "flux2"}},
            {name = "flux2_enable_prompt_expansion", type = "boolean", label = "Expand Prompt",
                default = false, description = "Let FLUX elaborate the instruction for richer detail; disable for literal wording.",
                show_when = {model = "flux2"}},
            {name = "flux2_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized; otherwise fal.ai still checks the image.",
                show_when = {model = "flux2"}},

            -- Flux 2 Pro
            {name = "flux2pro_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto lets the model infer output size from the references and instruction.",
                show_when = {model = "flux2pro"}},
            {name = "flux2pro_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "flux2pro"}},
            {name = "flux2pro_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "5", options = {"1", "2", "3", "4", "5"},
                description = "1 is strictest; 5 is most permissive.",
                show_when = {model = "flux2pro"}},
            {name = "flux2pro_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "flux2pro"}},
            {name = "flux2pro_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized; tolerance still controls moderation strictness.",
                show_when = {model = "flux2pro"}},

            -- Flux 2 Max. Same safety and sizing family as Flux 2 Pro.
            {name = "flux2max_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto lets the model infer output size from the references and instruction.",
                show_when = {model = "flux2max"}},
            {name = "flux2max_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "flux2max"}},
            {name = "flux2max_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "2", options = {"1", "2", "3", "4", "5"},
                description = "1 is strictest; 5 is most permissive.",
                show_when = {model = "flux2max"}},
            {name = "flux2max_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "flux2max"}},
            {name = "flux2max_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized; tolerance still controls moderation strictness.",
                show_when = {model = "flux2max"}},

            -- Flux 2 Flash. Fast variant with Turbo-like guidance controls.
            {name = "flux2flash_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "Output shape/size preset.", show_when = {model = "flux2flash"}},
            {name = "flux2flash_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "flux2flash"}},
            {name = "flux2flash_guidance_scale", type = "number", label = "Guidance Scale (CFG)",
                default = 2.5, min = 0, max = 20, step = 0.5,
                description = "How strongly the output follows the prompt.", show_when = {model = "flux2flash"}},
            {name = "flux2flash_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "flux2flash"}},
            {name = "flux2flash_enable_prompt_expansion", type = "boolean", label = "Expand Prompt",
                default = false, description = "Let FLUX elaborate the instruction for richer detail.",
                show_when = {model = "flux2flash"}},
            {name = "flux2flash_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "flux2flash"}},

            -- Flux 2 Flex. Configurable guidance and inference-step variant.
            {name = "flux2flex_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "Output shape/size preset.", show_when = {model = "flux2flex"}},
            {name = "flux2flex_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.", show_when = {model = "flux2flex"}},
            {name = "flux2flex_guidance_scale", type = "number", label = "Guidance Scale (CFG)",
                default = 3.5, min = 0, max = 20, step = 0.5,
                description = "How strongly the output follows the prompt.", show_when = {model = "flux2flex"}},
            {name = "flux2flex_num_inference_steps", type = "number", label = "Inference Steps",
                default = 28, min = 1, max = 100, step = 1,
                description = "More steps can refine detail but take longer.", show_when = {model = "flux2flex"}},
            {name = "flux2flex_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "2", options = {"1", "2", "3", "4", "5"},
                description = "1 is strictest; 5 is most permissive.", show_when = {model = "flux2flex"}},
            {name = "flux2flex_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "flux2flex"}},
            {name = "flux2flex_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "flux2flex"}},

            -- FLUX 3 Image Edit. Integer 0-4 safety tolerance, lowercase
            -- resolution tiers, no seed.
            {name = "model_info_flux3", type = "info", label = "FLUX 3 — Black Forest Labs' newest editor",
                description = "Up to 10 reference images with native 2K and 4K output, optional prompt expansion, and a five-level safety tolerance. No seed control; 4K can take several minutes.",
                show_when = {model = "flux3"}},
            {name = "flux3_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "21:9", "2:1", "16:9", "3:2", "7:5", "4:3", "5:4", "1:1",
                           "4:5", "3:4", "5:7", "2:3", "9:16", "1:2"},
                description = "auto follows the first reference image; fixed values reshape the result.",
                show_when = {model = "flux3"}},
            {name = "flux3_resolution", type = "select", label = "Resolution",
                default = "1k", options = {"512sq", "768sq", "1k", "2k", "4k"},
                description = "Output tier. 512sq and 768sq are small square previews; higher tiers take longer and cost more.",
                show_when = {model = "flux3"}},
            {name = "flux3_enable_prompt_expansion", type = "boolean", label = "Expand Prompt",
                default = false, description = "Let the model enrich the prompt while keeping its intent and the role of each reference.",
                show_when = {model = "flux3"}},
            {name = "flux3_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "2", options = {"0", "1", "2", "3", "4"},
                description = "0 is strictest; 4 is most permissive.",
                show_when = {model = "flux3"}},
            {name = "flux3_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.", show_when = {model = "flux3"}},

            -- FLUX.3 Klein Edit: the small open-weights FLUX 3, sized by an
            -- image_size preset or from the first reference.
            {name = "model_info_flux3klein", type = "info", label = "FLUX.3 Klein — fast, low-cost FLUX 3 editing",
                description = "Black Forest Labs' small open-weights FLUX 3. Up to 10 reference images, prompt expansion on by default, seed, and WebP output. Describe the whole target image, referring to inputs as \"the first image\" and so on.",
                show_when = {model = "flux3klein"}},
            {name = "flux3klein_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto keeps the first reference's size (one reference up to 4 MP, several up to 1 MP); presets force a shape.",
                show_when = {model = "flux3klein"}},
            {name = "flux3klein_enable_prompt_expansion", type = "boolean", label = "Expand Prompt",
                default = true, description = "Expand short instructions into a fuller caption of the target image.",
                show_when = {model = "flux3klein"}},
            {name = "flux3klein_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "flux3klein"}},
            {name = "flux3klein_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "flux3klein"}},
            {name = "flux3klein_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "flux3klein"}},

            -- Nano Banana 2.1. Like Nano Banana 2, but resolution starts at 1K
            -- and thinking is minimal|medium|high (no off).
            {name = "model_info_nanobanana21", type = "info", label = "Nano Banana 2.1 — improved character consistency",
                description = "Google's update to Nano Banana 2, with better single- and multi-character consistency. Up to 14 references, 1K-4K output, thinking, web search, and system instruction. No 0.5K tier.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "21:9", "16:9", "3:2", "4:3", "5:4", "1:1",
                           "4:5", "3:4", "2:3", "9:16", "4:1", "1:4", "8:1", "1:8"},
                description = "auto lets the model decide from references; extreme strip ratios are supported.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_resolution", type = "select", label = "Resolution",
                default = "1K", options = {"1K", "2K", "4K"},
                description = "Output tier. Higher tiers take longer and cost more.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "4", options = {"1", "2", "3", "4", "5", "6"},
                description = "1 blocks the most content; 6 is most permissive.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_seed", type = "number", label = "Seed (optional)",
                description = "Reuse the random starting point for more comparable results.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_thinking_level", type = "select", label = "Thinking Level",
                default = "medium", options = {"minimal", "medium", "high"},
                description = "More thinking can improve complex edits, with extra latency and cost. This model cannot turn thinking off.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_system_prompt", type = "text", label = "System Prompt (optional)",
                description = "Persistent style or behavior instruction, separate from the edit prompt.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_enable_web_search", type = "boolean", label = "Enable Web Search",
                default = false, description = "Ground time-sensitive edits in current web information; may add cost.",
                show_when = {model = "nanobanana21"}},
            {name = "nanobanana21_limit_generations", type = "boolean", label = "Limit Prompt-Requested Generations",
                default = true, description = "Ignore instructions asking for multiple images so this single-result action stays predictable.",
                show_when = {model = "nanobanana21"}},

            -- Krea 3 Edit
            {name = "model_info_krea3", type = "info", label = "Krea 3 — aesthetic multi-reference editing",
                description = "Krea's newest model. Up to 8 reference images (refer to them as <image-1> and so on), a quality (berry) or speed (jam) variant, and a reasoning level. Billed per megapixel, counting the references.",
                show_when = {model = "krea3"}},
            {name = "krea3_model", type = "select", label = "Variant",
                default = "berry", options = {"berry", "jam"},
                description = "berry favors quality and accepts a negative prompt; jam favors speed.",
                show_when = {model = "krea3"}},
            {name = "krea3_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto sizes the result near 2048 x 2048 following the references; presets force a shape.",
                show_when = {model = "krea3"}},
            {name = "krea3_reasoning_level", type = "select", label = "Reasoning Level",
                default = "low", options = {"low", "medium", "high"},
                description = "More reasoning can help complex edits; high bills 5 MP more per request.",
                show_when = {model = "krea3"}},
            {name = "krea3_negative_prompt", type = "text", label = "Negative Prompt (optional)",
                description = "Content or qualities to avoid. Used by the berry variant only.",
                show_when = {model = "krea3", krea3_model = "berry"}},
            {name = "krea3_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "krea3"}},
            {name = "krea3_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "krea3"}},
            {name = "krea3_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.", show_when = {model = "krea3"}},

            -- Nano Banana 2
            {name = "nanobanana2_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "1:1",
                options = {"21:9", "16:9", "3:2", "4:3", "5:4", "1:1",
                           "4:5", "3:4", "2:3", "9:16", "4:1", "1:4", "8:1", "1:8"},
                description = "Output shape, including extreme panorama/strip ratios. Use a source-like ratio to avoid reframing.",
                show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_resolution", type = "select", label = "Resolution",
                default = "1K", options = {"0.5K", "1K", "2K", "4K"},
                description = "Long-edge resolution tier. Higher tiers take longer and cost more.",
                show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "6", options = {"1", "2", "3", "4", "5", "6"},
                description = "1 blocks the most content; 6 is most permissive.",
                show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_seed", type = "number", label = "Seed (optional)",
                description = "Reuse the random starting point for more comparable results.", show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_thinking_level", type = "select", label = "Thinking Level",
                default = "off", options = {"off", "minimal", "high"},
                description = "off disables model thinking; minimal/high can improve complex edits with extra latency and cost.",
                show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_system_prompt", type = "text", label = "System Prompt (optional)",
                description = "Persistent style or behavior instruction, separate from the edit prompt.",
                show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_enable_web_search", type = "boolean", label = "Enable Web Search",
                default = false, description = "Ground time-sensitive edits in current web information; may add cost.",
                show_when = {model = "nanobanana2"}},
            {name = "nanobanana2_limit_generations", type = "boolean", label = "Limit Prompt-Requested Generations",
                default = true, description = "Ignore instructions asking for multiple/intermediate images so this single-result action stays predictable.",
                show_when = {model = "nanobanana2"}},

            -- Nano Banana Pro. Narrower aspect_ratio enum than Nano Banana 2 (no
            -- 4:1/1:4/8:1/1:8) and no 0.5K resolution.
            {name = "nanobananapro_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "21:9", "16:9", "3:2", "4:3", "5:4", "1:1",
                           "4:5", "3:4", "2:3", "9:16"},
                description = "auto lets the model decide from references; Pro does not support the extreme strip ratios of Nano Banana 2.",
                show_when = {model = "nanobananapro"}},
            {name = "nanobananapro_resolution", type = "select", label = "Resolution",
                default = "1K", options = {"1K", "2K", "4K"},
                description = "Output tier. Pro starts at 1K; higher tiers take longer and cost more.",
                show_when = {model = "nanobananapro"}},
            {name = "nanobananapro_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "nanobananapro"}},
            {name = "nanobananapro_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "6", options = {"1", "2", "3", "4", "5", "6"},
                description = "1 blocks the most content; 6 is most permissive.",
                show_when = {model = "nanobananapro"}},
            {name = "nanobananapro_seed", type = "number", label = "Seed (optional)",
                description = "Reuse the random starting point for more comparable results.", show_when = {model = "nanobananapro"}},
            {name = "nanobananapro_system_prompt", type = "text", label = "System Prompt (optional)",
                description = "Persistent style or behavior instruction, separate from the edit prompt.",
                show_when = {model = "nanobananapro"}},
            {name = "nanobananapro_enable_web_search", type = "boolean", label = "Enable Web Search",
                default = false, description = "Ground time-sensitive edits in current web information; may add cost.",
                show_when = {model = "nanobananapro"}},
            {name = "nanobananapro_limit_generations", type = "boolean", label = "Limit Prompt-Requested Generations",
                default = true, description = "Ignore instructions asking for multiple images so this single-result action stays predictable.",
                show_when = {model = "nanobananapro"}},

            -- Nano Banana Lite
            {name = "nanobanana_lite_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto", options = {"auto", "21:9", "16:9", "3:2", "4:3", "5:4", "1:1",
                           "4:5", "3:4", "2:3", "9:16", "4:1", "1:4", "8:1", "1:8"},
                description = "auto lets the model infer shape; extreme strip ratios are supported.",
                show_when = {model = "nanobanana_lite"}},
            {name = "nanobanana_lite_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "nanobanana_lite"}},
            {name = "nanobanana_lite_safety_tolerance", type = "select", label = "Safety Tolerance",
                default = "4", options = {"1", "2", "3", "4", "5", "6"},
                description = "1 blocks the most content; 6 is most permissive.",
                show_when = {model = "nanobanana_lite"}},
            {name = "nanobanana_lite_seed", type = "number", label = "Seed (optional)",
                description = "Reuse the random starting point for more comparable results.",
                show_when = {model = "nanobanana_lite"}},
            {name = "nanobanana_lite_thinking_level", type = "select", label = "Thinking Level",
                default = "off", options = {"off", "minimal", "high"},
                description = "off disables thinking; minimal/high can improve complex edits with extra latency and cost.",
                show_when = {model = "nanobanana_lite"}},
            {name = "nanobanana_lite_system_prompt", type = "text", label = "System Prompt (optional)",
                description = "Persistent style or behavior instruction, separate from the edit prompt.",
                show_when = {model = "nanobanana_lite"}},
            {name = "nanobanana_lite_limit_generations", type = "boolean", label = "Limit Prompt-Requested Generations",
                default = true, description = "Ignore instructions asking for multiple images so this single-result action stays predictable.",
                show_when = {model = "nanobanana_lite"}},

            -- GPT Image 2. Sized by an image_size enum rather than aspect ratio +
            -- resolution; `quality` drives both detail and cost (billed per token).
            {name = "gptimage2_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto infers size from references; presets force a specific output shape.",
                show_when = {model = "gptimage2"}},
            {name = "gptimage2_quality", type = "select", label = "Quality",
                default = "high", options = {"auto", "low", "medium", "high"},
                description = "Detail/cost tier. high is most detailed and most expensive; auto lets the model choose.",
                show_when = {model = "gptimage2"}},
            {name = "gptimage2_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "Use PNG or WebP for transparency; JPEG is smaller and always opaque.",
                show_when = {model = "gptimage2"}},
            {name = "gptimage2_background", type = "select", label = "Background",
                default = "auto", options = {"auto", "transparent", "opaque"},
                description = "transparent requires PNG or WebP; opaque forces a filled background.",
                show_when = {model = "gptimage2"}},

            -- GPT Image 2.5 Flare / Sunburst. Both endpoints expose the same
            -- multi-reference edit schema, including an optional mask.
            {name = "gptimage25_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto lets the model infer size from references; presets force a specific output shape.",
                show_when = {model = {"gptimage25_flare", "gptimage25_sunburst"}}},
            {name = "gptimage25_quality", type = "select", label = "Quality",
                default = "high", options = {"auto", "low", "medium", "high", "xhigh", "max"},
                description = "Detail/cost tier. xhigh and max are the newest premium tiers.",
                show_when = {model = {"gptimage25_flare", "gptimage25_sunburst"}}},
            {name = "gptimage25_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "Use PNG or WebP for transparency; JPEG is smaller and always opaque.",
                show_when = {model = {"gptimage25_flare", "gptimage25_sunburst"}}},
            {name = "gptimage25_background", type = "select", label = "Background",
                default = "auto", options = {"auto", "transparent", "opaque"},
                description = "transparent requires PNG or WebP; opaque forces a filled background.",
                show_when = {model = {"gptimage25_flare", "gptimage25_sunburst"}}},
            {name = "gptimage25_output_compression", type = "number", label = "Output Compression (optional)",
                min = 0, max = 100, step = 1,
                description = "JPEG/WebP compression quality from 0 to 100. Leave blank for fal.ai's default.",
                show_when = {model = {"gptimage25_flare", "gptimage25_sunburst"}}},
            {name = "gptimage25_mask_url", type = "text", label = "Mask URL (optional)",
                description = "A mask URL for localized edits. The mask must be hosted at a URL fal.ai can read.",
                show_when = {model = {"gptimage25_flare", "gptimage25_sunburst"}}},

            -- Qwen Image 3
            {name = "qwen3_negative_prompt", type = "text", label = "Negative Prompt (optional)",
                description = "Describe content or qualities to avoid; fal.ai accepts up to 500 characters.",
                show_when = {model = "qwen3"}},
            {name = "qwen3_image_size", type = "select", label = "Image Size",
                default = "square_hd",
                options = {"square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "Qwen's output-size presets; the shared aspect control is intentionally not sent to this endpoint.",
                show_when = {model = "qwen3"}},
            {name = "qwen3_enable_prompt_expansion", type = "boolean", label = "Expand Prompt",
                default = true, description = "Expand short instructions into richer prompts.", show_when = {model = "qwen3"}},
            {name = "qwen3_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Enable fal.ai's safety checker; your account may enforce moderation regardless.",
                show_when = {model = "qwen3"}},
            {name = "qwen3_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.", show_when = {model = "qwen3"}},
            {name = "qwen3_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "qwen3"}},

            -- Ideogram V4 image-to-image
            {name = "ideogram_v4_expansion_model", type = "select", label = "Prompt Expansion",
                default = "Medium", options = {"None", "Medium"},
                description = "None is literal; Medium uses Ideogram's fast prompt expansion.",
                show_when = {model = "ideogram_v4"}},
            {name = "ideogram_v4_image_size", type = "select", label = "Image Size",
                default = "auto",
                options = {"auto", "square_hd", "square", "portrait_4_3", "portrait_16_9",
                           "landscape_4_3", "landscape_16_9"},
                description = "auto matches the input size; presets force a specific output shape.",
                show_when = {model = "ideogram_v4"}},
            {name = "ideogram_v4_rendering_speed", type = "select", label = "Rendering Speed",
                default = "BALANCED", options = {"TURBO", "BALANCED", "QUALITY"},
                description = "TURBO is fastest; QUALITY uses more denoising steps for maximum detail.",
                show_when = {model = "ideogram_v4"}},
            {name = "ideogram_v4_acceleration", type = "select", label = "Acceleration",
                default = "none", options = {"none", "low", "regular", "high"},
                description = "Higher acceleration reduces latency and may trade some quality.",
                show_when = {model = "ideogram_v4"}},
            {name = "ideogram_v4_strength", type = "number", label = "Strength",
                default = 0.8, min = 0, max = 1, step = 0.05,
                description = "How much to transform the source. 1.0 ignores the source; lower values preserve more of it.",
                show_when = {model = "ideogram_v4"}},
            {name = "ideogram_v4_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a random seed for more comparable results.", show_when = {model = "ideogram_v4"}},
            {name = "ideogram_v4_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "ideogram_v4"}},
            {name = "ideogram_v4_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.", show_when = {model = "ideogram_v4"}},

            -- Seedream 5.0 Lite
            {name = "seedream5lite_image_size", type = "select", label = "Image Size",
                default = "auto_2K",
                options = {"auto_2K", "auto_3K", "auto_4K", "square_hd", "square", "portrait_4_3",
                           "portrait_16_9", "landscape_4_3", "landscape_16_9"},
                description = "auto sizes preserve the source ratio at the selected tier; fixed presets choose a shape.",
                show_when = {model = "seedream5lite"}},
            {name = "seedream5lite_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "seedream5lite"}},

            -- Seedream 5.0 Pro. auto_1K / auto_2K keep the source's aspect ratio and
            -- only set the target area; the fixed enums reshape to that ratio.
            {name = "seedream5_image_size", type = "select", label = "Image Size",
                default = "auto_2K",
                options = {"auto_2K", "auto_1K", "square_hd", "square", "portrait_4_3",
                           "portrait_16_9", "landscape_4_3", "landscape_16_9"},
                description = "auto_1K/auto_2K preserve the first source's ratio; fixed presets reshape to their named ratio.",
                show_when = {model = "seedream5"}},
            {name = "seedream5_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "seedream5"}},
            {name = "seedream5_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = false,
                description = "Enable fal.ai moderation. Unauthorized accounts may be checked even when this is off.",
                show_when = {model = "seedream5"}},

            -- Grok Imagine Image 2.0. Its own aspect_ratio enum, lowercase
            -- resolutions, and a low|medium quality dial.
            {name = "grok2_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto",
                options = {"auto", "2:1", "20:9", "19.5:9", "16:9", "4:3", "3:2", "1:1",
                           "2:3", "3:4", "9:16", "9:19.5", "9:20", "1:2"},
                description = "auto preserves the first input's aspect ratio; fixed values reshape the result.",
                show_when = {model = "grok2"}},
            {name = "grok2_resolution", type = "select", label = "Resolution",
                default = "1k", options = {"1k", "2k"},
                description = "1k is standard; 2k is the higher-resolution tier.",
                show_when = {model = "grok2"}},
            {name = "grok2_quality", type = "select", label = "Quality",
                default = "medium", options = {"low", "medium"},
                description = "medium is Grok's maximum quality; low is faster/cheaper.",
                show_when = {model = "grok2"}},
            {name = "grok2_output_format", type = "select", label = "Output Format",
                default = "png", options = {"jpeg", "png", "webp"},
                description = "JPEG is smallest; PNG is lossless; WebP balances size and transparency.",
                show_when = {model = "grok2"}},

            -- Meta Muse
            {name = "muse_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto", options = {"auto", "21:9", "16:9", "4:3", "3:2", "1:1", "2:3", "3:4", "9:16", "9:21"},
                description = "auto lets Muse choose dimensions from the request; otherwise force one of its nine supported ratios.",
                show_when = {model = "muse"}},
            {name = "muse_output_format", type = "select", label = "Output Format",
                default = "webp", options = {"jpeg", "png", "webp"},
                description = "WebP is Muse's compact default; PNG is lossless; JPEG is broadly compatible.",
                show_when = {model = "muse"}},

            -- Bria Fibo Edit 1.5
            {name = "fibo15_aspect_ratio", type = "select", label = "Aspect Ratio",
                default = "auto", options = {"auto", "1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9"},
                description = "auto keeps the first reference's ratio. A chosen ratio only applies when two or more references are sent.",
                show_when = {model = "fibo15"}},
            {name = "fibo15_seed", type = "number", label = "Seed",
                default = 5555, description = "Reuse the same seed and ordered references for more reproducible edits.",
                show_when = {model = "fibo15"}},

            -- Flux 1 Dev (image-to-image)
            {name = "strength", type = "number", label = "Strength", default = 0.95,
                min = 0.01, max = 1.0, step = 0.01,
                description = "How much the source may change. The live endpoint recommends high values and defaults to 0.95.",
                show_when = {model = "flux1dev"}},
            {name = "flux1dev_num_inference_steps", type = "number", label = "Inference Steps",
                default = 40, min = 10, max = 50, step = 1,
                description = "More steps can refine detail but take longer; the endpoint accepts 10-50.",
                show_when = {model = "flux1dev"}},
            {name = "flux1dev_guidance_scale", type = "number", label = "Guidance Scale (CFG)",
                default = 3.5, min = 1, max = 20, step = 0.5,
                description = "Prompt adherence. Very high values can over-constrain the image.",
                show_when = {model = "flux1dev"}},
            {name = "flux1dev_acceleration", type = "select", label = "Acceleration",
                default = "none", options = {"none", "regular", "high"},
                description = "Faster modes reduce latency and may trade some quality or reproducibility.",
                show_when = {model = "flux1dev"}},
            {name = "flux1dev_seed", type = "number", label = "Seed (optional)",
                description = "Reuse a seed for more reproducible results.", show_when = {model = "flux1dev"}},
            {name = "flux1dev_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "flux1dev"}},
            {name = "flux1dev_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"}, description = "JPEG is smaller; PNG is lossless.",
                show_when = {model = "flux1dev"}},

            {
                name = "extra_images", type = "entity_ref", entity = "resource",
                label = "Additional Images", multi = true,
                min = 0, max = 9,
                default = "trigger",
                description = "Ordered reference images. Ideogram V4 and Flux 1 Dev use only the trigger image; Qwen and Grok allow 3; FLUX.2 Turbo/Flash and Fibo allow 4; MAI 2.7 and Ideogram 4.6 allow 5 (4 with mask); Krea 3 allows 8; FLUX 3/3.1, Seedream, and Muse allow 10; Nano Banana 2.1/3 allow 14; GPT Image and MiniMax H3 allow 16.",
                show_when = { model = {"nanobanana3", "flux31", "flux31_fast",
                                       "gptimage26_sunburst", "gptimage26_flare",
                                       "seedream55", "muse2", "ideogram_v46",
                                       "mai27", "mai27_flash", "fibo2", "minimax_h3", "kling4",
                                       "flux3", "flux3klein", "krea3", "qwen3", "grok2",
                                       "nanobanana21", "nanobanana2", "nanobananapro", "nanobanana_lite",
                                       "gptimage25_sunburst", "gptimage25_flare", "gptimage2",
                                       "seedream5", "seedream5lite", "muse", "fibo15",
                                       "flux2", "flux2pro", "flux2max", "flux2flash", "flux2flex"} },
                filters = { content_types = IMAGE_CONTENT_TYPES },
            },

            OUTPUT_MODE_PARAM,
        },
        handler = make_handler("edit"),
    })

    -- Vectorize: detail + card
    mah.action({
        id = "vectorize",
        label = "Vectorize",
        description = "Convert raster image to SVG vector format",
        icon = "sparkles",
        entity = "resource",
        placement = {"detail", "card"},
        async = true,
        filters = { content_types = IMAGE_CONTENT_TYPES },
        params = {
            {name = "model", type = "select", label = "Model", default = "recraft",
                options = {"recraft", "recraft_pro", "ideogram_vector"},
                option_labels = {
                    recraft = "Recraft Vectorize ($0.01/image — fast default)",
                    recraft_pro = "Recraft Vectorize Pro ($0.04/image — sharp curves & stacking)",
                    ideogram_vector = "Ideogram Vector ($0.10/SVG — default or simple shapes)",
                },
                description = "Choose between fast Recraft tracing, Recraft Pro with shape-stacking control, or Ideogram Vector."},
            {name = "model_info_vectorize", type = "info", label = "Recraft Vectorize — fast raster to SVG",
                description = "Traces the source into editable vector paths ($0.01/image, checked " .. UPSCALE_PRICE_CHECKED_AT .. "). Best for logos, icons, flat graphics, and clean illustrations; photographs produce complex SVGs.",
                show_when = {model = "recraft"}},
            {name = "model_info_recraft_pro", type = "info", label = "Recraft Vectorize Pro — precision SVG paths",
                description = "Preserves sharp corners, straight lines, and smooth curves ($0.04/image, checked " .. UPSCALE_PRICE_CHECKED_AT .. "). Supports hierarchical or cut-out shape stacking; input must be PNG, JPEG, or WebP under 5 MB.",
                show_when = {model = "recraft_pro"}},
            {name = "model_info_ideogram_vector", type = "info", label = "Ideogram Vector — detailed or simplified SVG",
                description = "Converts PNG, JPEG, or WebP images (up to 50 MB) into editable SVG vectors ($0.10/SVG, checked " .. UPSCALE_PRICE_CHECKED_AT .. "). Choose default for finer detail or simple for fewer shapes.",
                show_when = {model = "ideogram_vector"}},
            {name = "recraft_pro_shape_stacking", type = "select", label = "Shape Stacking",
                default = "hierarchical", options = {"hierarchical", "cut_out"},
                description = "hierarchical stacks whole shapes on top of lower shapes; cut_out trims occluded areas so shapes do not overlap.",
                show_when = {model = "recraft_pro"}},
            {name = "recraft_pro_enable_safety_checker", type = "boolean", label = "Safety Checker",
                default = true, description = "Disable only if your fal.ai account is authorized.",
                show_when = {model = "recraft_pro"}},
            {name = "ideogram_vector_mode", type = "select", label = "Tracing Mode",
                default = "default", options = {"default", "simple"},
                description = "default preserves finer details; simple produces fewer, cleaner vector shapes.",
                show_when = {model = "ideogram_vector"}},
        },
        handler = make_handler("vectorize"),
    })

    -- Polish: detail only (post-processing finishing pass — typically run after a denoise / restore)
    mah.action({
        id = "polish",
        label = "Polish",
        description = "Sharpen the image (post-processing finishing pass, typically after Restore)",
        icon = "sparkles",
        entity = "resource",
        placement = {"detail"},
        async = true,
        filters = { content_types = IMAGE_CONTENT_TYPES },
        params = {
            {name = "model", type = "select", label = "Model", default = "post_processing",
                options = {"post_processing", "topaz_sharpen"},
                option_labels = {
                    post_processing = "Post Processing — configurable sharpening (basic/smart/CAS)",
                    topaz_sharpen = "Topaz Sharpen — blur-specific presets & Super Focus",
                },
                description = "Use lightweight configurable sharpening or Topaz's blur-specific professional models."},
            {name = "model_info_post_processing", type = "info", label = "Post Processing — configurable finishing pass",
                description = "Low-cost basic, edge-aware smart, or contrast-adaptive sharpening. Best after denoise when the image is already structurally sound.",
                show_when = {model = "post_processing"}},
            {name = "model_info_topaz_sharpen", type = "info", label = "Topaz Sharpen — match the blur type",
                description = "Choose a preset for lens blur, motion blur, portraits, wildlife, or severe defocus. Super Focus V3 is generative and best reserved for badly blurred inputs.",
                show_when = {model = "topaz_sharpen"}},
            {name = "sharpen_mode", type = "select", label = "Sharpen Mode",
                default = "smart",
                options = {"basic", "smart", "cas"},
                description = "basic is direct radius/strength; smart protects edges; cas is contrast-adaptive.",
                show_when = {model = "post_processing"}},

            -- basic
            {name = "sharpen_radius", type = "number", label = "Radius",
                default = 1, min = 1, max = 10, step = 1,
                description = "Blur radius used to find detail edges; larger values affect broader features.",
                show_when = {model = "post_processing", sharpen_mode = "basic"}},
            {name = "sharpen_alpha", type = "number", label = "Strength",
                default = 1, min = 0, max = 5, step = 0.1,
                description = "Basic sharpen intensity.",
                show_when = {model = "post_processing", sharpen_mode = "basic"}},

            -- smart (good default for post-denoise)
            {name = "noise_radius", type = "number", label = "Noise Radius",
                default = 7, min = 1, max = 20, step = 1,
                description = "Neighborhood used to distinguish noise from real structure.",
                show_when = {model = "post_processing", sharpen_mode = "smart"}},
            {name = "preserve_edges", type = "number", label = "Preserve Edges",
                default = 0.75, min = 0, max = 1, step = 0.05,
                description = "Higher values protect strong edges from halos and oversharpening.",
                show_when = {model = "post_processing", sharpen_mode = "smart"}},
            {name = "smart_sharpen_strength", type = "number", label = "Strength",
                default = 5, min = 0, max = 20, step = 0.5,
                description = "Smart sharpen intensity.",
                show_when = {model = "post_processing", sharpen_mode = "smart"}},
            {name = "smart_sharpen_ratio", type = "number", label = "Ratio",
                default = 0.5, min = 0, max = 1, step = 0.05,
                description = "Balance between fine-detail sharpening and edge protection.",
                show_when = {model = "post_processing", sharpen_mode = "smart"}},

            -- cas (Contrast-Adaptive Sharpen)
            {name = "cas_amount", type = "number", label = "CAS Amount",
                default = 0.8, min = 0, max = 1, step = 0.05,
                description = "Contrast-Adaptive Sharpen intensity; high values can produce halos.",
                show_when = {model = "post_processing", sharpen_mode = "cas"}},

            {name = "topaz_sharpen_model", type = "select", label = "Sharpen Model",
                default = "Auto Sharpen",
                options = {"Standard", "Strong", "Lens Blur V2", "Motion Blur", "Natural",
                           "Refocus", "Wildlife", "Portrait", "Auto Sharpen", "Super Focus V3", "Super Focus V2"},
                description = "Auto Sharpen chooses broadly; match Lens/Motion/Portrait/Wildlife when known. Super Focus generatively reconstructs severe blur.",
                show_when = {model = "topaz_sharpen"}},
            {name = "topaz_sharpen_output_format", type = "select", label = "Output Format",
                default = "jpeg", options = {"jpeg", "png"},
                description = "JPEG is smaller; PNG is lossless.", show_when = {model = "topaz_sharpen"}},

            OUTPUT_MODE_PARAM,
        },
        handler = make_handler("polish"),
    })

    mah.log("info", "[fal.ai] init: registered 7 actions (colorize, adjust, upscale, restore, edit, vectorize, polish)")

    -- Generate Image page
    mah.page("generate", function(ctx)
        mah.log("info", "[fal.ai] generate page: accessed")

        local api_key = mah.get_setting("api_key")
        if not api_key or api_key == "" then
            mah.log("error", "[fal.ai] generate page: API key not configured")
            return '<div class="p-8">'
                .. '<p class="text-red-600">FAL.AI API key not configured. Please set it in plugin settings.</p></div>'
        end

        -- Check if this is a form submission
        local params = ctx.params or {}
        local prompt = params.prompt

        if prompt and prompt ~= "" then
            -- Every value below is clamped to what the form can offer before it
            -- reaches a builder; see GENERATE_ASPECT_RATIOS and friends.
            local model = params.model or GENERATE_MODELS[1].id
            local aspect_ratio = one_of(params.aspect_ratio, GENERATE_ASPECT_RATIOS, "1:1")
            local resolution = one_of(params.resolution, GENERATE_RESOLUTIONS, "1K")
            -- safety_tolerance arrives as a form string ("1".."6"); fal.ai expects a string enum here.
            local safety_tolerance = one_of(params.safety_tolerance, GENERATE_SAFETY, "6")
            local output_format = one_of(params.output_format, GENERATE_OUTPUT_FORMATS, "jpeg")
            local quality = one_of(params.quality, GENERATE_QUALITY, "high")
            local reasoning_effort = one_of(params.reasoning_effort, GENERATE_REASONING_EFFORT, "high")
            local background = one_of(params.background, GENERATE_BACKGROUND, "auto")
            local thinking_level = one_of(params.thinking_level, GENERATE_THINKING, "medium")
            local style_preset = one_of(params.style_preset, GENERATE_STYLE_PRESETS, "No Style")
            local fibo2_style = one_of(params.fibo2_style, GENERATE_FIBO2_STYLES, "")
            local expansion_model = one_of(params.expansion_model, GENERATE_EXPANSION_MODEL, "Medium")
            local style_match = one_of(params.style_match, GENERATE_STYLE_MATCH, nil)
            local acceleration = one_of(params.acceleration, GENERATE_ACCELERATION, "none")
            local seedream_lite_image_size = one_of(params.seedream_lite_image_size,
                GENERATE_SEEDREAM_LITE_IMAGE_SIZES, "auto_2K")
            local seed = tonumber(params.seed)
            if seed then seed = math.floor(seed) end
            local output_compression = tonumber(params.output_compression)
            if output_compression then
                output_compression = math.floor(math.max(0, math.min(100, output_compression)))
            end
            local style_scale = math.max(0, tonumber(params.style_scale) or 1)

            -- A group-limited caller's mah.db refuses a new resource with no
            -- owner inside its subtree, and fal.ai bills before the save. Place
            -- the result in the caller's scope group, decided here, before any
            -- paid call; an unscoped caller keeps an ownerless result.
            local owner_id = nil
            local principal = ctx.principal
            if principal and principal.scopeGroupId ~= nil then
                owner_id = tonumber(principal.scopeGroupId)
            end

            mah.log("info", "[fal.ai] generate page: starting async job, model=" .. model .. ", prompt=" .. prompt:sub(1, 100) .. ", safety=" .. safety_tolerance)

            -- Start async job and return immediately
            local job_id = mah.start_job("Generate: " .. prompt:sub(1, 40), function(jid)
                mah.job_progress(jid, 10, "Preparing request...")

                -- The job can run well after the page was submitted, and the
                -- caller may have been moved out of that scope group since.
                -- mah.db here is bound to the live actor, so a group it can no
                -- longer see reads as absent: stop before the paid request
                -- instead of paying and then failing to save.
                if owner_id then
                    local owner_group, owner_err = mah.db.get_group(owner_id)
                    if not owner_group then
                        mah.job_fail(jid, "Cannot save into group #" .. tostring(owner_id)
                            .. " any more: " .. tostring(owner_err or "not accessible")
                            .. ". Nothing was sent to fal.ai.")
                        return
                    end
                end

                local spec = generate_model_by_id(model)
                local endpoint = spec.endpoint
                local payload = spec.build({
                    prompt = prompt,
                    aspect_ratio = aspect_ratio,
                    resolution = resolution,
                    safety_tolerance = safety_tolerance,
                    output_format = output_format,
                    quality = quality,
                    reasoning_effort = reasoning_effort,
                    background = background,
                    output_compression = output_compression,
                    seed = seed,
                    thinking_level = thinking_level,
                    system_prompt = params.system_prompt or "",
                    enable_web_search = params.enable_web_search == "true",
                    enable_image_search = params.enable_image_search == "true",
                    negative_prompt = params.negative_prompt or "",
                    enable_prompt_expansion = params.enable_prompt_expansion ~= "false",
                    enable_safety_checker = params.enable_safety_checker ~= "false",
                    expansion_model = expansion_model,
                    acceleration = acceleration,
                    seedream_lite_image_size = seedream_lite_image_size,
                    style_preset = style_preset,
                    fibo2_style = fibo2_style,
                    style_id = params.style_id or "",
                    style_match = style_match,
                    style_reference_urls = params.style_reference_urls or "",
                    style_scale = style_scale,
                    recraft_colors = params.recraft_colors or "",
                    recraft_background_color = params.recraft_background_color or "",
                })

                mah.log("info", "[fal.ai] generate job: endpoint=" .. endpoint
                    .. ", aspect_ratio=" .. tostring(payload.aspect_ratio)
                    .. ", image_size=" .. tostring(payload.image_size)
                    .. ", resolution=" .. tostring(payload.resolution))

                mah.job_progress(jid, 20, "Submitting to fal.ai...")

                local ok, result_or_err = pcall(fal_submit_and_wait, endpoint, payload, api_key, jid, 20, 70)
                if not ok then
                    mah.job_fail(jid, tostring(result_or_err))
                    return
                end
                local result = result_or_err

                local result_url = get_result_url(result)
                if not result_url then
                    mah.job_fail(jid, "No image URL in API response")
                    return
                end

                mah.job_progress(jid, 85, "Saving result...")

                local safe_prompt = prompt:gsub("[^%w%s_-]", ""):gsub("%s+", "_"):sub(1, 40)
                local extension
                if spec.extension ~= nil then
                    extension = spec.extension
                else
                    extension = ({jpeg = "jpg", png = "png", webp = "webp"})[payload.output_format] or "jpg"
                end
                local filename = "generated_" .. safe_prompt
                    .. (extension ~= "" and ("." .. extension) or "")

                local new_resource, create_err = mah.db.create_resource_from_url(result_url, {
                    name = filename,
                    description = "Generated by fal.ai: " .. prompt,
                    owner_id = owner_id,
                })

                if not new_resource then
                    mah.job_fail(jid, "Failed to save: " .. (create_err or "unknown"))
                    return
                end

                mah.log("info", "[fal.ai] generate job: created resource #" .. tostring(new_resource.id))
                mah.job_complete(jid, {
                    message = "Created resource #" .. tostring(new_resource.id),
                    redirect = "/resource?id=" .. tostring(new_resource.id),
                })
            end)

            return '<div class="p-8">'
                .. '<p class="text-green-600 mb-4">Generation started! Track progress in the Jobs panel '
                .. '(<kbd>Ctrl+Shift+D</kbd>).</p>'
                .. '<p class="text-gray-500 text-sm mb-6">Prompt: ' .. html_escape(prompt) .. '</p>'
                .. '<hr class="my-6" /><h2 class="text-lg font-bold mb-4">Generate Another</h2>'
                .. generate_form(model)
                .. '</div>'
        end

        mah.log("info", "[fal.ai] generate page: displaying form")
        return '<div class="p-8">'
            .. generate_form()
            .. '</div>'
    end, { title = "Generate image" })

    -- Documentation
    local price_examples = {}
    local price_models = {"topaz", "bria_exact", "bria", "seedvr", "recraft_crisp", "topaz_transparent",
        "nanobanana3_upsample", "topaz_generative", "topaz_creative",
        "clarity", "crystal", "creative", "bria_creative", "recraft_creative",
        "esrgan", "aura_sr"}
    for _, model in ipairs(price_models) do
        local endpoint = model == "topaz" and FAL_ENDPOINTS.topaz_precision or FAL_ENDPOINTS[model]
        price_examples[#price_examples + 1] = {
            title = model,
            code = UPSCALE_PRICES[model],
            notes = "Source: https://fal.ai/models/" .. endpoint,
        }
    end
    mah.doc({
        name = "upscale-pricing",
        label = "Upscaler Costs",
        description = "Last-known fal.ai prices in USD, checked " .. UPSCALE_PRICE_CHECKED_AT .. ".",
        category = "Action",
        examples = price_examples,
        notes = {
            "Published rates are bundled with the plugin and remain visible without an API key or network lookup. They do not refresh automatically and are not the final charge for a job. Check fal.ai before large batches.",
            "MP means one million pixels. Topaz bills started output-MP blocks, rounded up: a 25 MP Precision result costs $0.16 at this snapshot. Other MP rates follow each endpoint's billing definition; compute-second totals depend on billed runtime.",
            "SeedVR seamless has its own price: https://fal.ai/models/fal-ai/seedvr/upscale/image/seamless.",
            "Open-source code or open weights do not make hosted fal.ai inference free. Provider licenses and desktop subscriptions are separate from these API charges.",
        },
    })
    mah.doc({
        name = "getting-started",
        label = "Getting Started",
        description = "Set up the fal.ai plugin for AI-powered image processing.",
        examples = {
            { title = "Configure API key", code = "Go to Plugin Settings and enter your FAL.AI API key." },
        },
        notes = {
            "Requires a fal.ai API key (get one at fal.ai).",
            "Supported input formats: PNG, JPEG, WebP, GIF, TIFF, BMP.",
            "Each action has a 'Save Result As' toggle: 'version' adds a new version to the source resource, 'clone' creates a new resource (with name, description, owner, meta, tags, groups, and notes copied from the source).",
            "Vectorize always clones — its SVG output cannot be a version of a raster source.",
        },
    })

    mah.doc({
        name = "colorize",
        label = "Colorize",
        description = "Colorize black-and-white images with DDColor or Topaz Colorize.",
        category = "Action",
        attrs = {
            { name = "model", type = "select", default = "ddcolor", description = "ddcolor is fast and simple; topaz_colorize is Topaz Labs' current professional archival colorization model." },
            { name = "topaz_colorize_output_format", type = "select", default = "jpeg", description = "JPEG or lossless PNG (Topaz only)." },
        },
        notes = {
            "Best results with grayscale photographs.",
            "Result is added as a new version of the original resource.",
            "Available from both detail view and card view.",
        },
    })

    mah.doc({
        name = "adjust",
        label = "Adjust Color & Lighting",
        description = "Correct exposure, lighting, or white balance with Topaz Labs.",
        category = "Action",
        attrs = {
            { name = "model", type = "select", default = "adjust_v2", description = "adjust_v2 fixes exposure/lighting; white_balance removes color casts." },
            { name = "output_format", type = "select", default = "jpeg", description = "JPEG or lossless PNG." },
        },
        notes = {
            "Uses topaz/adjust/image and preserves source resolution.",
            "Available from both detail view and card view.",
        },
    })

    mah.doc({
        name = "upscale",
        label = "Upscale",
        description = "Increase image resolution using AI upscaling models.",
        category = "Action",
        attrs = {
            { name = "model", type = "select", default = "clarity", description = "Grouped by fidelity, generative detail, and classic super-resolution: topaz (Precision), bria_exact, bria, seedvr, recraft_crisp, topaz_transparent, nanobanana3_upsample, topaz_generative (Wonder 4 & Redefine), topaz_creative, clarity, crystal, creative, bria_creative, recraft_creative, esrgan, aura_sr. Each model's inline guide includes a dated last-known cost; see Upscaler Costs for sources." },
            { name = "bria_exact_*", type = "various", description = "Bria Upscale Exact controls: upscale_factor (1-8), input_sharpness (0.1-1), preserve_alpha, output_format (auto|png|jpeg), optional seed (shown when model=bria_exact)." },
            { name = "nanobanana3_upsample_*", type = "various", description = "Nano Banana 3 Upsample controls: resolution (2K|4K|8K), output_format (jpeg|png|webp), safety_tolerance (1-6) (shown when model=nanobanana3_upsample)." },
            { name = "clarity_*", type = "various", description = "Clarity controls: prompt, negative_prompt, upscale_factor, creativity, resemblance, guidance_scale, num_inference_steps (shown when model=clarity)" },
            { name = "crystal_*", type = "various", description = "Crystal controls: scale_factor, creativity (0 = most conservative, up to 10), output_format (shown when model=crystal)" },
            { name = "esrgan_*", type = "various", description = "ESRGAN controls: esrgan_model variant, scale, face mode, output_format (shown when model=esrgan)" },
            { name = "creative_*", type = "various", description = "Creative Upscaler controls: prompt, scale, creativity, detail, shape_preservation (shown when model=creative)" },
            { name = "seedvr_*", type = "various", description = "SeedVR controls: upscale_mode (factor|target), upscale_factor or target_resolution, noise_scale, output_format, seamless (switches to the seamless-tiling endpoint) (shown when model=seedvr)" },
            { name = "bria_preserve_alpha", type = "boolean", default = "true", description = "Preserve alpha channel (shown when model=bria_creative)" },
            { name = "bria_*", type = "various", description = "Bria Increase Resolution controls: desired_increase (2 or 4), output_type (png or jpeg), preserve_color, precision_preserve_alpha (PNG only). Shown when model=bria." },
            { name = "topaz_*", type = "various", description = "Topaz Precision exposes preset (including Faces), scale, subject/face handling, compression/denoise/sharpen overrides, and format. Generative exposes Wonder 4/3.5/3, Recover/Recovery, and Redefine controls; Creative exposes Bloom controls; Transparent is fixed 4x PNG." },
            { name = "aura_sr_*", type = "various", description = "Aura SR controls: checkpoint (v1|v2, default v2), upscale_factor, overlapping_tiles (shown when model=aura_sr)" },
        },
        examples = {
            { title = "Bria Upscale Exact", code = "Content-preserving enlargement up to 8x that recovers structure from compressed sources.", notes = "Model: bria/upscale/image/exact" },
            { title = "Nano Banana 3 Upsample", code = "Google's generative upsampler targeting 2K, 4K, or 8K while preserving composition.", notes = "Model: google/nano-banana-3/upsample" },
            { title = "Clarity Upscaler (default)", code = "Uses prompt-guided upscaling with quality-focused defaults.", notes = "Model: fal-ai/clarity-upscaler" },
            { title = "Crystal Upscaler", code = "Clarity AI upscaler for faces and portraits. Creativity 0 minimizes creative changes but does not guarantee identical facial detail.", notes = "Model: clarityai/crystal-upscaler" },
            { title = "ESRGAN", code = "4x upscaling with RealESRGAN_x4plus model.", notes = "Model: fal-ai/esrgan" },
            { title = "Creative Upscaler", code = "AI-enhanced upscaling with creative interpretation.", notes = "Model: fal-ai/creative-upscaler" },
            { title = "SeedVR", code = "High-quality upscaling with SeedVR model. Enable Seamless Tiling for textures and repeating patterns.", notes = "Models: fal-ai/seedvr/upscale/image, fal-ai/seedvr/upscale/image/seamless" },
            { title = "Bria Creative", code = "Creative upscaling by Bria AI.", notes = "Model: bria/upscale/creative" },
            { title = "Topaz Precision", code = "Faithful professional upscaling with source-specific presets including Faces.", notes = "Model: topaz/upscale/image/precision" },
            { title = "Topaz Generative", code = "Rebuild missing detail with Wonder 4, Wonder 3.5/3, Recover, Recovery, or prompt-guided Redefine.", notes = "Model: topaz/upscale/image/generative" },
            { title = "Topaz Creative / Transparent", code = "Bloom creatively enhances AI art; Transparent preserves alpha in a fixed 4x PNG.", notes = "Models: topaz/upscale/image/creative, topaz/upscale/image/transparent" },
            { title = "Bria Increase Resolution", code = "Choose bria for content-preserving 2x/4x enlargement with PNG alpha and color-cast controls.", notes = "Model: bria/increase-resolution" },
            { title = "Recraft Crisp / Creative", code = "Choose recraft_crisp for economical detail refinement or recraft_creative for richer reconstruction. Both accept PNG only; the plugin converts supported raster inputs without resizing. Conversion of animated GIFs uses the first frame; converted formats do not retain embedded metadata or color profiles.", notes = "Models: fal-ai/recraft/upscale/crisp, fal-ai/recraft/upscale/creative" },
            { title = "Aura SR", code = "Tile-based 4x GAN. Use checkpoint=v2 for JPEG-degraded inputs.", notes = "Model: fal-ai/aura-sr" },
        },
        notes = {
            "Result is added as a new version of the original resource.",
            "Available from both detail view and card view.",
        },
    })

    mah.doc({
        name = "restore",
        label = "Restore",
        description = "Restore and enhance old or damaged photographs using AI.",
        category = "Action",
        attrs = {
            { name = "model", type = "select", default = "photo_restoration", description = "Backends: photo_restoration (combined aging), codeformer (faces), NAFNet (noise/blur), Topaz Restore (damage/detail), and Topaz Denoise (high ISO/night)." },
            { name = "fix_colors / remove_scratches / enhance_resolution / aspect_ratio", type = "various", description = "photo_restoration controls. aspect_ratio defaults to 'auto', which picks the closest enum to the source's actual dimensions. Other options: 1:1, 16:9, 9:16, 4:3, 3:4. (Shown when model=photo_restoration.)" },
            { name = "codeformer_*", type = "various", description = "CodeFormer controls: fidelity (identity vs. quality, 0-1), upscale_factor (1-4), face_upscale, aligned, only_center_face. (Shown when model=codeformer.)" },
            { name = "nafnet_seed", type = "number", description = "Optional seed for nafnet_denoise / nafnet_deblur reproducibility." },
            { name = "topaz_restore_* / topaz_denoise_*", type = "various", description = "Topaz preset and JPEG/PNG format. Recover 3 rebuilds detail, Dust-Scratch V2 repairs film damage; Denoise presets range from Normal to generative Denoise Max." },
        },
        examples = {
            { title = "Photo restoration (default)", code = "Combined color/scratch/quality fix in one pass.", notes = "Model: fal-ai/image-apps-v2/photo-restoration. Always reshapes to a 4K aspect_ratio enum; 'auto' matches the source's actual ratio." },
            { title = "Old portrait", code = "Use CodeFormer with fidelity 0.5-0.7 for old family photos with faces.", notes = "Model: fal-ai/codeformer. Preserves aspect ratio exactly." },
            { title = "Old scene/landscape", code = "Use Topaz Restore (Recover 3) for degraded non-portrait photos.", notes = "Model: topaz/restore/image. Keeps source resolution." },
            { title = "JPEG / compression artifacts", code = "Use NAFNet Denoise on heavily-recompressed images (WhatsApp / Instagram screenshots, social-media downloads).", notes = "Model: fal-ai/nafnet/denoise. Pure restoration — preserves resolution and aspect ratio. Pair with an Upscale step (Bria Upscale Exact, SeedVR2, or Aura SR v2) if you also need to scale up." },
            { title = "Motion blur / camera shake", code = "Use NAFNet Deblur. Run after Denoise if both blur and compression artifacts are present.", notes = "Model: fal-ai/nafnet/deblur. Preserves resolution and aspect ratio." },
            { title = "Topaz professional restore", code = "Use Recover 3 for missing natural detail or Dust-Scratch V2 for archival film damage.", notes = "Model: topaz/restore/image" },
            { title = "Topaz high-ISO denoise", code = "Choose Normal, Strong, Extreme, or generative Denoise Max by noise severity.", notes = "Model: topaz/denoise/image" },
        },
        notes = {
            "photo_restoration combines scratches, color fading, and resolution repair, but always 4K-reshapes to one of {1:1, 16:9, 9:16, 4:3, 3:4}. 'auto' picks the closest enum to the source. Topaz Restore instead keeps source resolution and specializes in natural-detail recovery or dust/scratch cleanup.",
            "codeformer preserves aspect ratio exactly but doesn't do explicit color/scratch repair — it is face restoration + super-resolution. Pair it with the Colorize action if the source is also color-faded.",
            "Result is added as a new version of the original resource.",
            "Available from both detail view and card view.",
        },
    })

    mah.doc({
        name = "edit",
        label = "AI Edit",
        description = "Edit an image using a text prompt and AI models.",
        category = "Action",
        attrs = {
            { name = "prompt", type = "text", required = true, description = "Text description of the desired edit" },
            { name = "model", type = "select", default = "flux31_fast", description = "Grouped into Latest Flagships (Nano Banana 3, FLUX 3.1 / Fast, GPT Image 2.6 Sunburst / Flare, Seedream 5.5, Muse Image 2, Ideogram 4.6, MAI-Image-2.7 / Flash, Bria Fibo 2.0, MiniMax H3, Kling V4), Specialists & Open Weights (FLUX.3 Klein, Krea 3, Qwen Image 3, Grok Imagine 2.0, Nano Banana Lite, FLUX.1 Dev), and Previous Generation." },
            { name = "nanobanana3_*", type = "various", description = "Nano Banana 3 controls: aspect ratio, 1K-8K resolution, transparent/opaque background, output format, safety tolerance, thinking level, mask URL, system prompt, seed, web & image search, and generation limit (up to 14 refs)." },
            { name = "flux31_*", type = "various", description = "FLUX 3.1 / Fast controls: aspect ratio, 1k-4k resolution, prompt expansion, integer 0-4 safety tolerance, and JPEG/PNG (up to 10 refs; no seed)." },
            { name = "gptimage26_*", type = "various", description = "GPT Image 2.6 Flare/Sunburst controls: image size, six quality tiers, reasoning effort, mask URL, background, format, JPEG/WebP compression, and safety checker (up to 16 refs)." },
            { name = "seedream55_* / muse2_* / ideogram_v46_*", type = "various", description = "Seedream 5.5 adds transparent PNG backgrounds (10 refs); Muse Image 2 supports flexible aspect ratios (10 refs); Ideogram 4.6 adds regular/high edit precision, quality tiers, masks, and up to 4 extra references." },
            { name = "mai27_* / fibo2_* / minimax_h3_* / kling4_*", type = "various", description = "MAI-Image-2.7/Flash support up to 5 refs, 1K/2K, and transparency; Fibo 2.0 supports 4 refs and masks; MiniMax H3 supports 16 refs; Kling V4 supports 2K/4K/8K." },
            { name = "flux2_* / flux3_* / flux3klein_* / nanobanana* / gptimage2* / qwen3_* / seedream5* / grok2_* / muse_* / fibo15_* / krea3_* / ideogram_v4_* / flux1dev_*", type = "various", description = "Model-specific controls shown only when that model is selected." },
            { name = "extra_images", type = "entity_ref", description = "Additional resource IDs sent alongside the source. Ideogram V4 and Flux 1 Dev use only the trigger image; all other editors consume the references, with per-model ceilings enforced by the request builder." },
        },
        examples = {
            { title = "Change background", code = 'Prompt: "change the background to a sunset beach"' },
            { title = "High-precision typography or transparent edit", code = 'Use Nano Banana 3, GPT Image 2.6 Sunburst, or Ideogram 4.6 for complex edits, text, or transparent backgrounds.' },
            { title = "Fast general edit (default)", code = 'Use FLUX 3.1 Fast for quick, low-cost multi-reference edits up to 4K.', notes = "Model: blackforestlabs/flux-3.1/fast/edit-image" },
        },
        notes = {
            "Result is added as a new version of the original resource.",
            "Available from detail view only.",
            "Ideogram V4 and Flux 1 Dev accept only the trigger image. Every other edit model accepts multiple input images via the 'Additional Images' picker; the trigger image is included by default.",
            "The picker's nine-image maximum is shared by every model. The request builder enforces model-specific ceilings with clear errors for Qwen/Grok (3), FLUX.2 Turbo/Flash and Fibo 1.5/2.0 (4), MAI 2.7 and Ideogram 4.6 (5, or 4 with mask), Krea 3 (8), FLUX 3/3.1/Klein, Seedream, and Muse (10), Nano Banana 2.1/3 (14), and GPT Image / MiniMax H3 (16).",
        },
    })

    mah.doc({
        name = "polish",
        label = "Polish",
        description = "Sharpen an image as a finishing pass. Useful after a Restore (NAFNet Denoise especially) to recover detail that the denoise step softened.",
        category = "Action",
        attrs = {
            { name = "model", type = "select", default = "post_processing", description = "post_processing provides configurable basic/smart/CAS sharpening; topaz_sharpen provides blur-specific professional presets and generative Super Focus." },
            { name = "sharpen_mode", type = "select", default = "smart", description = "basic, smart, or CAS; shown only when model=post_processing." },
            { name = "sharpen_radius / sharpen_alpha", type = "various", description = "Basic-mode controls; shown when model=post_processing and sharpen_mode=basic." },
            { name = "noise_radius / preserve_edges / smart_sharpen_strength / smart_sharpen_ratio", type = "various", description = "Smart-mode controls; shown when model=post_processing and sharpen_mode=smart." },
            { name = "cas_amount", type = "number", default = "0.8", description = "CAS strength 0-1; shown when model=post_processing and sharpen_mode=cas." },
            { name = "topaz_sharpen_model", type = "select", default = "Auto Sharpen", description = "Blur-specific Topaz preset, including Lens Blur, Motion Blur, Portrait, Wildlife, and generative Super Focus; shown when model=topaz_sharpen." },
            { name = "topaz_sharpen_output_format", type = "select", default = "jpeg", description = "JPEG or lossless PNG; shown when model=topaz_sharpen." },
        },
        notes = {
            "The configurable mode uses fal-ai/post-processing's sharpen group. Topaz mode uses topaz/sharpen/image and keeps source resolution.",
            "Recommended workflow: Restore (NAFNet Denoise) → Polish (smart mode) → optional Upscale.",
            "Result is added as a new version of the original resource by default.",
        },
    })

    mah.doc({
        name = "vectorize",
        label = "Vectorize",
        description = "Convert a raster image to SVG vector format using Recraft or Ideogram.",
        category = "Action",
        attrs = {
            { name = "model", type = "select", default = "recraft", description = "recraft (fast default, $0.01/image), recraft_pro (sharp corners/curves + shape stacking, $0.04/image), or ideogram_vector (default/simple tracing, $0.10/SVG)." },
            { name = "recraft_pro_shape_stacking / recraft_pro_enable_safety_checker", type = "various", description = "Recraft Vectorize Pro controls: hierarchical or cut_out shape stacking and safety checker." },
            { name = "ideogram_vector_mode", type = "select", default = "default", description = "Ideogram Vector mode: default preserves finer details; simple uses fewer shapes." },
        },
        notes = {
            "Creates a new SVG resource (does not add a version).",
            "Available from both detail view and card view.",
        },
    })

    mah.doc({
        name = "generate",
        label = "Generate Image",
        description = "Generate images from text prompts using AI models.",
        category = "Page",
        attrs = {
            { name = "prompt", type = "text", required = true, description = "Text description of the image to generate" },
            { name = "model", type = "select", default = "nanobanana3", description = "Grouped into Latest Flagships (Nano Banana 3, FLUX 3.1 / Fast, GPT Image 2.6 Sunburst / Flare, Seedream 5.5, Muse Image 2, Ideogram 4.6, MAI-Image-2.7 / Flash, Bria Fibo 2.0, MiniMax H3, Kling V4), Style & Design (Recraft V4.1 Flash V2, Recraft V4 Style / Pro, Krea 3, Krea 2 Turbo Style, Qwen Image 3, Grok Imagine 2.0), and Previous Generation." },
            { name = "resolution", type = "select", default = "1K", description = "0.5K-8K union. Values map to each model's native tier where supported (8K on Nano Banana 3 and Kling V4; 1K/2K on MAI 2.7, Grok 2, and Fibo 2.0; 1MP/4MP on Fibo 1.5)." },
            { name = "aspect_ratio", type = "select", default = "1:1", description = "Shared aspect union; image-size models receive the closest supported preset while model-specific controls handle native size enums." },
            { name = "safety_tolerance / enable_safety_checker", type = "various", description = "Shown only for models that declare each control. FLUX 3/3.1 shift 1-6 onto their integer 0-4 scale." },
            { name = "output_format / seed / quality / reasoning_effort / background / output_compression", type = "various", description = "Controls reveal dynamically for the chosen model; transparent backgrounds automatically switch JPEG to PNG." },
            { name = "thinking_level / system_prompt / enable_web_search / enable_image_search", type = "various", description = "Nano Banana controls; image search is available on Nano Banana 3." },
            { name = "fibo2_style / style_preset / style_id / style_match / style_reference_urls", type = "various", description = "Bria Fibo 2.0 style presets, Fibo 1.5 presets, Recraft style ID/colors/references, and Krea 2 Turbo Style references." },
        },
        examples = {
            { title = "Basic generation", code = 'Prompt: "a serene mountain landscape at golden hour"' },
            { title = "Text, layout, or transparent output", code = 'Use Nano Banana 3, GPT Image 2.6 Sunburst, Ideogram 4.6, or Seedream 5.5 when you need readable text or transparent backgrounds.' },
        },
        notes = {
            "Accessible via the Generate image page in the Plugins menu.",
            "Uses asynchronous job processing; track progress with Ctrl+Shift+D.",
            "Generated images are saved as new resources.",
            "The form dynamically displays only the controls supported by the selected model and remembers your chosen model when generating another image.",
        },
    })

    mah.log("info", "[fal.ai] init: plugin fully initialized")
end
