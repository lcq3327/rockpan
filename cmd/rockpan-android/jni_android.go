//go:build android && cgo

package main

/*
#include <jni.h>
#include <stdlib.h>

extern char* RockPanStart(char* cfgJSON);
extern char* RockPanCall(char* reqJSON);
extern char* RockPanStop(void);
extern void  RockPanFreeString(char* ptr);

static jstring rp_wrap_result(JNIEnv* env, char* out) {
	if (out == NULL) {
		return (*env)->NewStringUTF(env, "{\"ok\":false,\"err\":\"null native response\"}");
	}
	jstring jres = (*env)->NewStringUTF(env, out);
	RockPanFreeString(out);
	return jres;
}

JNIEXPORT jstring JNICALL
Java_io_rockpan_app_core_RockPanNative_nativeStart(JNIEnv* env, jclass clazz, jstring cfgJson) {
	(void)clazz;
	const char* utf = cfgJson != NULL ? (*env)->GetStringUTFChars(env, cfgJson, NULL) : "";
	char* out = RockPanStart((char*)utf);
	if (cfgJson != NULL && utf != NULL) {
		(*env)->ReleaseStringUTFChars(env, cfgJson, utf);
	}
	return rp_wrap_result(env, out);
}

JNIEXPORT jstring JNICALL
Java_io_rockpan_app_core_RockPanNative_nativeCall(JNIEnv* env, jclass clazz, jstring reqJson) {
	(void)clazz;
	const char* utf = reqJson != NULL ? (*env)->GetStringUTFChars(env, reqJson, NULL) : "";
	char* out = RockPanCall((char*)utf);
	if (reqJson != NULL && utf != NULL) {
		(*env)->ReleaseStringUTFChars(env, reqJson, utf);
	}
	return rp_wrap_result(env, out);
}

JNIEXPORT jstring JNICALL
Java_io_rockpan_app_core_RockPanNative_nativeStop(JNIEnv* env, jclass clazz) {
	(void)clazz;
	char* out = RockPanStop();
	return rp_wrap_result(env, out);
}
*/
import "C"
