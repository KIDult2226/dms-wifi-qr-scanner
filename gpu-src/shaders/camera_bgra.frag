#version 450

layout(binding = 1) uniform sampler2D tex;
layout(location = 0) in vec2 v_uv;
layout(location = 0) out vec4 fragColor;

void main() {
    vec4 c = texture(tex, v_uv);
    fragColor = vec4(c.b, c.g, c.r, 1.0);
}
