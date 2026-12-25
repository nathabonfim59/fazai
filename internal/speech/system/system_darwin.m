//go:build darwin && cgo

#import <AVFoundation/AVFoundation.h>
#include <string.h>
#include "system_darwin.h"

// Says when a line ended. Which thread it is called on isn't documented, hence the lock.
@interface FZVoiceDelegate : NSObject <AVSpeechSynthesizerDelegate>
@property(atomic, strong) AVSpeechUtterance *over;
@end

@implementation FZVoiceDelegate
- (void)speechSynthesizer:(AVSpeechSynthesizer *)s didFinishSpeechUtterance:(AVSpeechUtterance *)u {
	self.over = u;
}
- (void)speechSynthesizer:(AVSpeechSynthesizer *)s didCancelSpeechUtterance:(AVSpeechUtterance *)u {
	self.over = u;
}
@end

// All of this belongs to fz_voice_queue.
static AVSpeechSynthesizer *fz_voice_synth;
static FZVoiceDelegate *fz_voice_delegate; // the synthesizer holds it weakly
static AVSpeechUtterance *fz_voice_line;
static bool fz_voice_heard; // the synthesizer has said that it speaks this line

// Runs body on one queue, for the synthesizer isn't documented as safe to call from several
// threads, and Go moves between them.
static void fz_voice_on_queue(void (^body)(void)) {
	static dispatch_queue_t queue;
	static dispatch_once_t once;
	dispatch_once(&once, ^{ queue = dispatch_queue_create("fazai.voice", DISPATCH_QUEUE_SERIAL); });
	dispatch_sync(queue, ^{
		@autoreleasepool {
			@try {
				body();
			} @catch (id e) {
			}
		}
	});
}

char *fz_voice_list(void) {
	__block char *out = NULL;
	fz_voice_on_queue(^{
		NSMutableString *list = [NSMutableString string];
		NSCharacterSet *breaks = NSCharacterSet.controlCharacterSet;
		for (AVSpeechSynthesisVoice *v in [AVSpeechSynthesisVoice speechVoices]) {
			int traits = 0;
			if (v.voiceTraits & AVSpeechSynthesisVoiceTraitIsNoveltyVoice) traits |= 1;
			if (v.voiceTraits & AVSpeechSynthesisVoiceTraitIsPersonalVoice) traits |= 2;
			NSString *name = [[v.name componentsSeparatedByCharactersInSet:breaks] componentsJoinedByString:@" "];
			[list appendFormat:@"%@\t%@\t%@\t%ld\t%d\n", v.identifier, name, v.language, (long)v.quality, traits];
		}
		const char *s = list.UTF8String;
		if (s) out = strdup(s);
	});
	return out;
}

int fz_voice_speak(const char *identifier, const char *text, float rate, float volume) {
	__block int result = FZ_VOICE_FAILED;
	fz_voice_on_queue(^{
		NSString *words = [NSString stringWithUTF8String:text];
		NSString *name = [NSString stringWithUTF8String:identifier];
		if (!words || !name) return;
		// Without a voice macOS would take the user's default one, which can be another app's.
		AVSpeechSynthesisVoice *voice = [AVSpeechSynthesisVoice voiceWithIdentifier:name];
		if (!voice || ![voice.identifier isEqualToString:name]) {
			result = FZ_VOICE_MISSING;
			return;
		}
		if (!fz_voice_synth) {
			fz_voice_delegate = [FZVoiceDelegate new];
			fz_voice_synth = [AVSpeechSynthesizer new];
			fz_voice_synth.delegate = fz_voice_delegate;
		}
		AVSpeechUtterance *line = [AVSpeechUtterance speechUtteranceWithString:words];
		line.voice = voice;
		line.rate = rate;
		line.volume = volume;
		fz_voice_line = line;
		fz_voice_heard = false;
		[fz_voice_synth speakUtterance:line];
		result = FZ_VOICE_OK;
	});
	return result;
}

int fz_voice_busy(void) {
	__block int busy = 0;
	fz_voice_on_queue(^{
		if (!fz_voice_line || fz_voice_delegate.over == fz_voice_line) return;
		// The delegate may need a run loop that a fazai without windows doesn't have. The
		// synthesizer's own word then ends the line, once it has started.
		bool speaking = fz_voice_synth.isSpeaking;
		if (speaking) fz_voice_heard = true;
		busy = speaking || !fz_voice_heard;
	});
	return busy;
}

void fz_voice_stop(void) {
	fz_voice_on_queue(^{
		[fz_voice_synth stopSpeakingAtBoundary:AVSpeechBoundaryImmediate];
		// A line that never started has no end to wait for.
		fz_voice_heard = true;
	});
}

void fz_voice_rest(void) {
	fz_voice_on_queue(^{
		[fz_voice_synth stopSpeakingAtBoundary:AVSpeechBoundaryImmediate];
		fz_voice_synth.delegate = nil;
		fz_voice_synth = nil;
		fz_voice_delegate = nil;
		fz_voice_line = nil;
	});
}
