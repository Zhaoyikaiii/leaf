"""在 ANGLE 的离屏 ES 3 上下文中回放 graphGL.test.mjs 采集的指令，返回像素采样。"""
import base64
import ctypes as c
import json
import os
from pathlib import Path
import sys

root = Path(os.environ['WUWEI_ANGLE_DIR'])
ext = '.dylib' if sys.platform == 'darwin' else '.so'
egl = c.CDLL(str(root / ('libEGL' + ext)))
gl = c.CDLL(str(root / ('libGLESv2' + ext)))


def handle(fn, *args):
    fn.restype = c.c_void_p
    ptr = fn(*args)
    if not ptr:
        raise RuntimeError(fn.__name__, hex(egl.eglGetError()))
    return c.c_void_p(ptr)


def ints(*args):
    return (c.c_int * len(args))(*args)


def floats(values):
    return (c.c_float * len(values))(*values)


# EGL_PLATFORM_ANGLE，选择 Vulkan 后端和 SwiftShader 软件设备。
display = handle(egl.eglGetPlatformDisplay, 0x3202, None, (c.c_ssize_t * 5)(0x3203, 0x3450, 0x3209, 0x3487, 0x3038))
if not egl.eglInitialize(display, None, None):
    raise RuntimeError(hex(egl.eglGetError()))
config, count = c.c_void_p(), c.c_int()
attrs = ints(0x3033, 1, 0x3040, 0x40, 0x3024, 8, 0x3023, 8, 0x3022, 8, 0x3021, 8, 0x3038)
if not egl.eglChooseConfig(display, attrs, c.byref(config), 1, c.byref(count)) or not count.value:
    raise RuntimeError('No RGBA8 pbuffer')
width, height, calls = json.load(sys.stdin)
context = handle(egl.eglCreateContext, display, config, None, ints(0x3098, 3, 0x3038))
surface = handle(egl.eglCreatePbufferSurface, display, config, ints(0x3057, width, 0x3056, height, 0x3038))
if not egl.eglMakeCurrent(display, surface, surface, context):
    raise RuntimeError(hex(egl.eglGetError()))
gl.glGetString.restype = c.c_char_p
renderer = gl.glGetString(0x1F01).decode()


def check(obj, kind, status):
    ok = c.c_int()
    getattr(gl, 'glGet' + kind + 'iv')(obj, status, c.byref(ok))
    if not ok.value:
        log = c.create_string_buffer(4096)
        getattr(gl, 'glGet' + kind + 'InfoLog')(obj, 4096, None, log)
        raise RuntimeError(log.value.decode())


objects, samples = {}, []
for name, *args in calls:
    if name == 'sample':
        rgba = (c.c_ubyte * 4)()
        gl.glReadPixels(args[0], height - 1 - args[1], 1, 1, 0x1908, 0x1401, rgba)
        samples.append(list(rgba))
    elif name == 'createProgram':
        objects[args[0]] = gl.glCreateProgram()
    elif name == 'createShader':
        objects[args[0]] = gl.glCreateShader(args[1])
    elif name in ('createBuffer', 'createTexture', 'createVertexArray'):
        obj = c.c_uint()
        getattr(gl, 'glGen' + name[6:] + 's')(1, c.byref(obj))
        objects[args[0]] = obj.value
    else:
        fn = getattr(gl, 'gl' + name[0].upper() + name[1:])
        args = [objects[a] if isinstance(a, str) and a in objects else a for a in args]
        if name == 'shaderSource':
            fn(args[0], 1, c.byref(c.c_char_p(args[1].encode())), None)
        elif name == 'bufferData':
            target, data, usage = args
            if isinstance(data, list):
                fn(target, c.c_ssize_t(len(data) * 4), floats(data), usage)
            else:
                fn(target, c.c_ssize_t(data), None, usage)
        elif name == 'bufferSubData':
            target, offset, data = args
            fn(target, c.c_ssize_t(offset), c.c_ssize_t(len(data) * 4), floats(data))
        elif name == 'vertexAttribPointer':
            fn(*args[:-1], c.c_void_p(args[-1]))
        elif name == 'texSubImage2D':
            fn(*args[:-1], base64.b64decode(args[-1]))
        elif name.startswith('uniform'):
            loc = gl.glGetUniformLocation(program, args[0].encode())
            if loc < 0:
                raise ValueError(args[0])
            if name == 'uniform4fv':
                fn(loc, len(args[1]) // 4, floats(args[1]))
            elif name == 'uniform1i':
                fn(loc, args[1])
            else:
                fn(loc, *map(c.c_float, args[1:]))
        else:
            fn(*args)
            if name == 'useProgram':
                program = args[0]
            elif name == 'compileShader':
                check(args[0], 'Shader', 0x8B81)
            elif name == 'linkProgram':
                check(args[0], 'Program', 0x8B82)
    error = gl.glGetError()
    if error:
        raise RuntimeError(name, hex(error))
print(json.dumps([renderer, samples]))
