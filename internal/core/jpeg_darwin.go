package core

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework ImageIO -framework CoreGraphics
#include <stdlib.h>
#import <Foundation/Foundation.h>
#import <ImageIO/ImageIO.h>
#import <CoreGraphics/CoreGraphics.h>

// The provider borrows Go's RGBA buffer for this synchronous call only.
// Keep full pixel arrays out of WebKit's IPC and JavaScript garbage collector.
static void *previewJPEG(void *pixels, int w, int h, int *size) {
 @autoreleasepool {
  CGColorSpaceRef space=CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
  CGDataProviderRef source=CGDataProviderCreateWithData(NULL,pixels,w*h*4,NULL);
  CGImageRef image=CGImageCreate(w,h,8,32,w*4,space,kCGBitmapByteOrder32Big|kCGImageAlphaNoneSkipLast,source,NULL,false,kCGRenderingIntentDefault);
  CGDataProviderRelease(source);
  CGColorSpaceRelease(space);
  if(!image) return NULL;
  NSMutableData *data=[NSMutableData data];
  CGImageDestinationRef dest=CGImageDestinationCreateWithData((__bridge CFMutableDataRef)data,CFSTR("public.jpeg"),1,NULL);
  BOOL ok=NO;
  if(dest) {
    CGImageDestinationAddImage(dest,image,(__bridge CFDictionaryRef)@{(__bridge NSString *)kCGImageDestinationLossyCompressionQuality:@0.82});
    ok=CGImageDestinationFinalize(dest);
    CFRelease(dest);
  }
  CGImageRelease(image);
  if(!ok||!data.length)return NULL;
  *size=(int)data.length;
  void *out=malloc(data.length);
  if(out)memcpy(out,data.bytes,data.length);
  return out;
 }
}
*/
import "C"
import "unsafe"

func encodePreview(p []byte, w, h int) ([]byte, error) {
	var n C.int
	data := C.previewJPEG(unsafe.Pointer(&p[0]), C.int(w), C.int(h), &n)
	if data == nil {
		return nil, errRPC
	}
	defer C.free(data)
	return C.GoBytes(data, n), nil
}
