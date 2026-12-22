#version 450

layout(std140, binding = 0) uniform buf {
    mat4 mvp;
} ubuf;

layout(location = 0) in vec2 pos;
layout(location = 1) in vec2 uv;
layout(location = 0) out vec2 v_uv;

void main() {
    v_uv = uv;
    gl_Position = ubuf.mvp * vec4(pos, 0.0, 1.0);
}
