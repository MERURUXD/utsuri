// Probe the host independently of libmpv and the app's graphics bindings.
#define GL_SILENCE_DEPRECATION
#include <OpenGL/OpenGL.h>
#include <stdio.h>

int main(void) {
    CGLPixelFormatAttribute attributes[] = {
        kCGLPFAOpenGLProfile, (CGLPixelFormatAttribute)kCGLOGLPVersion_3_2_Core,
        kCGLPFAAccelerated, kCGLPFAAllowOfflineRenderers, 0
    };
    CGLPixelFormatObj format = NULL;
    GLint count = 0;
    CGLError err = CGLChoosePixelFormat(attributes, &format, &count);
    int available = err == kCGLNoError && format && count > 0;
    if (format)
        CGLDestroyPixelFormat(format);
    if (err == kCGLBadPixelFormat || (err == kCGLNoError && count == 0)) {
        puts("unavailable");
        return 0;
    }
    if (!available) {
        fprintf(stderr, "CGLChoosePixelFormat failed (%d)\n", err);
        return 1;
    }
    puts("available");
    return 0;
}
