.pragma library

// Parses the ZXing Wi-Fi QR payload ("WIFI:T:WPA;S:name;P:secret;H:true;;").
// Escaped separators (\\ \; \, \: \") are resolved inside values.
function parseFields(raw) {
    const fields = {};
    let i = 5; // after "WIFI:"
    while (i < raw.length) {
        while (i < raw.length && raw[i] === ";")
            i++;
        if (i >= raw.length)
            break;

        let key = "";
        let closed = false;
        while (i < raw.length) {
            const c = raw[i];
            if (c === "\\" && i + 1 < raw.length) {
                key += raw[i + 1];
                i += 2;
                continue;
            }
            if (c === ":") {
                i++;
                closed = true;
                break;
            }
            if (c === ";") {
                i++;
                break;
            }
            key += c;
            i++;
        }
        if (!closed)
            continue;

        let value = "";
        while (i < raw.length && raw[i] !== ";") {
            const c = raw[i];
            if (c === "\\" && i + 1 < raw.length) {
                const next = raw[i + 1];
                if ("\\;,:\"".indexOf(next) >= 0) {
                    value += next;
                    i += 2;
                    continue;
                }
            }
            value += c;
            i++;
        }
        if (i < raw.length && raw[i] === ";")
            i++;

        const normalizedKey = key.trim().toUpperCase();
        if (normalizedKey.length > 0)
            fields[normalizedKey] = value;
    }
    return fields;
}

function parse(text) {
    if (typeof text !== "string")
        return null;
    const raw = text.trim();
    if (!/^WIFI:/i.test(raw))
        return null;

    const fields = parseFields(raw);
    if (typeof fields.S !== "string" || fields.S.length === 0)
        return null;

    const typeRaw = (fields.T || "").trim();
    const type = typeRaw.toUpperCase();
    let security = "unknown";
    let enterprise = false;
    switch (type) {
    case "":
    case "NOPASS":
        security = "none";
        break;
    case "WPA":
    case "WPA2":
    case "WPA/WPA2":
        security = "wpa-psk";
        break;
    case "SAE":
    case "WPA3":
        security = "sae";
        break;
    case "WEP":
        security = "wep";
        break;
    case "OWE":
        security = "owe";
        break;
    case "WPA2-EAP":
    case "WPA-EAP":
    case "EAP":
        security = "wpa-eap";
        enterprise = true;
        break;
    }

    const openNetwork = security === "none" || security === "owe";
    return {
        ssid: fields.S,
        password: openNetwork || enterprise ? "" : (fields.P || ""),
        security: security,
        type: typeRaw,
        hidden: /^(true|1|yes)$/i.test((fields.H || "").trim()),
        secured: !openNetwork,
        enterprise: enterprise
    };
}

// Options for NetworkService.connectToWifi. A visible network lets the backend
// derive WPA/WPA3 from the access point; hidden and open networks need the type.
function connectionOptions(parsed) {
    const options = {};
    if (!parsed)
        return options;
    if (parsed.hidden)
        options.hidden = true;
    if (parsed.hidden || parsed.security === "none" || parsed.security === "owe")
        options.security = parsed.security;
    return options;
}
