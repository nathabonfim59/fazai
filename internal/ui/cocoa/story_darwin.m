//go:build darwin && cgo

#include "native.h"
#include "form.h"
#include "story.h"

// A text to read. A plain NSTextView keeps the Tab and Esc keys, and only some keys scroll one that
// can't be edited.
@interface FZUIStory : NSTextView
@property(nonatomic) int ctl;
@end

// Keeps the first line in view when the width changes.
@interface FZUIStoryScroll : NSScrollView
// A text view made with a container of its own doesn't keep its text alive.
@property(nonatomic, strong) NSTextStorage *text;
@end

static NSUInteger fz_ui_story_top(NSTextView *t) {
	NSPoint p = t.enclosingScrollView.contentView.bounds.origin;
	p.x = 0;
	p.y = MAX(0, p.y - t.textContainerOrigin.y);
	CGFloat part = 0;
	NSUInteger glyph = [t.layoutManager glyphIndexForPoint:p inTextContainer:t.textContainer fractionOfDistanceThroughGlyph:&part];
	return t.layoutManager.numberOfGlyphs ? [t.layoutManager characterIndexForGlyphAtIndex:glyph] : 0;
}

// Where a character's line starts in the text view.
static CGFloat fz_ui_story_y(NSTextView *t, NSUInteger at) {
	NSLayoutManager *m = t.layoutManager;
	if (at >= t.textStorage.length) return 0;
	return [m lineFragmentRectForGlyphAtIndex:[m glyphIndexForCharacterAtIndex:at] effectiveRange:NULL].origin.y;
}

static void fz_ui_story_go(NSTextView *t, CGFloat y) {
	NSClipView *clip = t.enclosingScrollView.contentView;
	CGFloat most = MAX(0, t.frame.size.height - clip.bounds.size.height);
	[clip scrollToPoint:NSMakePoint(0, MIN(MAX(0, y), most))];
	[t.enclosingScrollView reflectScrolledClipView:clip];
}

// The next link after a place, or the last one before it.
static NSRange fz_ui_story_link(NSAttributedString *text, NSUInteger from, BOOL back) {
	NSRange found = NSMakeRange(NSNotFound, 0);
	for (NSUInteger at = 0; at < text.length;) {
		NSRange r;
		id link = [text attribute:NSLinkAttributeName atIndex:at longestEffectiveRange:&r inRange:NSMakeRange(0, text.length)];
		if (link && back && NSMaxRange(r) <= from) found = r;
		if (link && !back && r.location >= from) return r;
		at = NSMaxRange(r);
	}
	return found;
}

@implementation FZUIStory
// Every other way to select comes through here.
- (void)setSelectedRanges:(NSArray<NSValue *> *)ranges affinity:(NSSelectionAffinity)affinity stillSelecting:(BOOL)still {
	[super setSelectedRanges:ranges affinity:affinity stillSelecting:still];
	uint64_t form = still ? 0 : fz_ui_form_id(self.window);
	if (form) fz_ui_go_form_tell(form, fz_ui_form_moved);
}
- (void)toLink:(BOOL)back {
	NSRange sel = self.selectedRange;
	NSUInteger from = !sel.length ? fz_ui_story_top(self) : back ? sel.location : NSMaxRange(sel);
	NSRange to = fz_ui_story_link(self.textStorage, from, back);
	if (to.location == NSNotFound) return;
	self.selectedRange = to;
	[self scrollRangeToVisible:to];
}
- (void)clickedOnLink:(id)link atIndex:(NSUInteger)at { [self pressedAt:at]; }
- (void)pressedAt:(NSUInteger)at {
	fz_ui_go_form_pick(fz_ui_form_id(self.window), self.ctl, (int)at, fz_ui_form_cause(self.window));
}
- (void)keyDown:(NSEvent *)e {
	NSEventModifierFlags held = e.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagShift |
						       NSEventModifierFlagOption | NSEventModifierFlagControl);
	NSString *s = e.charactersIgnoringModifiers;
	unichar key = s.length ? [s characterAtIndex:0] : 0;
	if (key == NSBackTabCharacter || (key == NSTabCharacter && held == NSEventModifierFlagShift)) {
		[self.window selectKeyViewPrecedingView:self];
		return;
	}
	if (held) {
		[super keyDown:e];
		return;
	}
	NSClipView *clip = self.enclosingScrollView.contentView;
	CGFloat y = clip.bounds.origin.y, page = clip.bounds.size.height, line = 3 * self.enclosingScrollView.verticalLineScroll;
	switch (key) {
	case NSTabCharacter:
		[self.window selectKeyViewFollowingView:self];
		return;
	case 0x1B:
		[self.window cancelOperation:self];
		return;
	case NSLeftArrowFunctionKey:
	case NSRightArrowFunctionKey:
		[self toLink:key == NSLeftArrowFunctionKey];
		return;
	case NSUpArrowFunctionKey:
		y -= line;
		break;
	case NSDownArrowFunctionKey:
		y += line;
		break;
	case NSPageUpFunctionKey:
		y -= page - line;
		break;
	case NSPageDownFunctionKey:
	case ' ':
		y += page - line;
		break;
	case NSCarriageReturnCharacter:
	case NSEnterCharacter:
		[self pressedAt:self.selectedRange.location];
		return;
	case NSHomeFunctionKey:
		y = 0;
		break;
	case NSEndFunctionKey:
		y = self.frame.size.height;
		break;
	default:
		[super keyDown:e];
		return;
	}
	fz_ui_story_go(self, y);
}
@end

@implementation FZUIStoryScroll
- (void)setFrame:(NSRect)to {
	NSTextView *t = self.documentView;
	if (NSEqualRects(to, self.frame) || !t.textStorage.length) {
		[super setFrame:to];
		return;
	}
	NSUInteger top = fz_ui_story_top(t);
	CGFloat off = self.contentView.bounds.origin.y - fz_ui_story_y(t, top);
	[super setFrame:to];
	[self tile];
	[t.layoutManager ensureLayoutForTextContainer:t.textContainer];
	fz_ui_story_go(t, fz_ui_story_y(t, top) + off);
}
@end

NSView *fz_ui_story_new(int kind, int ctl, const fz_ui_pair *ink, NSString *text) {
	NSRect r = NSMakeRect(0, 0, 100, 20);
	// Its own layout manager, so that heights are exact however long the text is.
	NSTextStorage *store = [NSTextStorage new];
	NSLayoutManager *layout = [NSLayoutManager new];
	NSTextContainer *box = [[NSTextContainer alloc] initWithSize:NSMakeSize(r.size.width, CGFLOAT_MAX)];
	box.widthTracksTextView = YES;
	[store addLayoutManager:layout];
	[layout addTextContainer:box];
	FZUIStory *t = [[FZUIStory alloc] initWithFrame:r textContainer:box];
	t.ctl = ctl;
	t.editable = NO;
	t.selectable = YES;
	t.verticallyResizable = YES;
	t.horizontallyResizable = NO;
	t.minSize = NSZeroSize;
	t.maxSize = NSMakeSize(CGFLOAT_MAX, CGFLOAT_MAX);
	t.autoresizingMask = NSViewWidthSizable;
	t.font = fz_ui_form_font(NO);
	t.textColor = ink ? fz_ui_ink(ink->light, ink->dark) : NSColor.labelColor;
	BOOL story = kind == fz_ui_ctl_story;
	t.drawsBackground = story;
	t.backgroundColor = NSColor.textBackgroundColor;
	t.textContainerInset = story ? NSMakeSize(8, 8) : NSZeroSize;
	box.lineFragmentPadding = 0;
	t.string = text;

	FZUIStoryScroll *s = [[FZUIStoryScroll alloc] initWithFrame:r];
	s.text = store;
	s.hasVerticalScroller = YES;
	s.scrollerStyle = NSScrollerStyleOverlay;
	s.autohidesScrollers = YES;
	s.drawsBackground = story;
	s.borderType = story ? NSBezelBorder : NSNoBorder;
	s.documentView = t;
	return s;
}

static NSTextView *fz_ui_story(void *form, int ctl) {
	NSView *v = fz_ui_form_inner(form, ctl);
	return [v isKindOfClass:FZUIStory.class] ? (NSTextView *)v : nil;
}

static NSDictionary *fz_ui_story_look(const fz_ui_run *r) {
	NSMutableParagraphStyle *p = [NSMutableParagraphStyle new];
	p.paragraphSpacingBefore = r->above;
	p.firstLineHeadIndent = r->in;
	p.headIndent = r->in;
	NSFont *font = fz_ui_form_font(NO);
	switch (r->ink) {
	case 2:
		font = [NSFont boldSystemFontOfSize:NSFont.systemFontSize];
		break;
	case 3:
		font = [NSFont monospacedSystemFontOfSize:NSFont.smallSystemFontSize weight:NSFontWeightRegular];
		break;
	}
	NSMutableDictionary *d = [@{
		NSFontAttributeName : font,
		NSForegroundColorAttributeName : r->own ? fz_ui_ink(r->colour.light, r->colour.dark) : NSColor.labelColor,
		NSParagraphStyleAttributeName : p,
	} mutableCopy];
	if (r->ink == 6) d[NSLinkAttributeName] = @"fazai:step"; // clickedOnLink: takes it
	return d;
}

char *fz_ui_story_write(void *form, int ctl, int at, int n, const char *text, const fz_ui_run *runs, int count) {
	FZ_UI_TRY
		FZ_UI_MAIN
		NSTextView *t = fz_ui_story(form, ctl);
		if (!t) return fz_ui_error(@"no such text");
		NSString *s = [NSString stringWithUTF8String:text];
		NSTextStorage *store = t.textStorage;
		if (!s) return fz_ui_error(@"not a text");
		if (at < 0 || n < 0 || (NSUInteger)at + (NSUInteger)n > store.length) return fz_ui_error(@"no such place in the text");
		NSMutableAttributedString *put = [[NSMutableAttributedString alloc] initWithString:s];
		for (int i = 0; i < count; i++) {
			if (runs[i].at < 0 || runs[i].len < 0 || (NSUInteger)runs[i].at + (NSUInteger)runs[i].len > s.length)
				return fz_ui_error(@"a run outside the text");
			if (runs[i].ink == 6 && runs[i].own)
				t.linkTextAttributes = @{
					NSForegroundColorAttributeName : fz_ui_ink(runs[i].colour.light, runs[i].colour.dark),
					NSUnderlineStyleAttributeName : @(NSUnderlineStyleSingle),
					NSCursorAttributeName : NSCursor.pointingHandCursor,
				};
			[put setAttributes:fz_ui_story_look(&runs[i]) range:NSMakeRange((NSUInteger)runs[i].at, (NSUInteger)runs[i].len)];
		}

		NSUInteger from = (NSUInteger)at, old = (NSUInteger)n, top = fz_ui_story_top(t);
		CGFloat off = t.enclosingScrollView.contentView.bounds.origin.y - fz_ui_story_y(t, top);
		NSRange sel = t.selectedRange, on = NSMakeRange(0, 0);
		// "Show more" selected, and about to be "Show less".
		BOOL link = sel.length && sel.location >= from && NSMaxRange(sel) <= from + old &&
			    [store attribute:NSLinkAttributeName atIndex:sel.location longestEffectiveRange:&on inRange:NSMakeRange(0, store.length)] &&
			    NSEqualRanges(on, sel);
		[store beginEditing];
		[store replaceCharactersInRange:NSMakeRange(from, old) withAttributedString:put];
		[store endEditing];
		// A place after what was replaced moves with its text, one inside stays inside.
		NSUInteger (^moved)(NSUInteger) = ^NSUInteger(NSUInteger c) {
			if (c <= from) return c;
			return c >= from + old ? c - old + s.length : MIN(c, from + (s.length ? s.length - 1 : 0));
		};
		NSUInteger a = moved(sel.location), b = moved(NSMaxRange(sel));
		NSRange again = link ? fz_ui_story_link(put, 0, NO) : NSMakeRange(NSNotFound, 0);
		t.selectedRange = again.location == NSNotFound ? NSMakeRange(a, b - a) : NSMakeRange(from + again.location, again.length);
		[t.layoutManager ensureLayoutForTextContainer:t.textContainer];
		[t sizeToFit];
		if (store.length) fz_ui_story_go(t, fz_ui_story_y(t, MIN(moved(top), store.length - 1)) + off);
	FZ_UI_CATCH
}

int fz_ui_story_caret(void *form, int ctl) {
	int at = 0;
	@autoreleasepool { @try {
		at = (int)fz_ui_story(form, ctl).selectedRange.location;
	FZ_UI_QUIET
	return at;
}

int fz_ui_story_at_end(void *form, int ctl) {
	int end = 0;
	@autoreleasepool { @try {
		NSTextView *t = fz_ui_story(form, ctl);
		end = t && NSMaxY(t.enclosingScrollView.contentView.bounds) >= t.frame.size.height - 4;
	FZ_UI_QUIET
	return end;
}

void fz_ui_story_scroll(void *form, int ctl, int end) {
	@autoreleasepool { @try {
		NSTextView *t = fz_ui_story(form, ctl);
		if (!end) t.selectedRange = NSMakeRange(0, 0);
		if (t) fz_ui_story_go(t, end ? t.frame.size.height : 0);
	FZ_UI_QUIET
}

char *fz_ui_story_state(void *form, int ctl, int *from, int *to, double *y) {
	char *text = NULL;
	@autoreleasepool { @try {
		NSTextView *t = fz_ui_story(form, ctl);
		*from = (int)t.selectedRange.location;
		*to = (int)NSMaxRange(t.selectedRange);
		*y = t.enclosingScrollView.contentView.bounds.origin.y;
		text = strdup(t.string.UTF8String ?: "");
	FZ_UI_QUIET
	return text;
}

void fz_ui_story_select(void *form, int ctl, int from, int to, double y) {
	@autoreleasepool { @try {
		NSTextView *t = fz_ui_story(form, ctl);
		t.selectedRange = NSMakeRange((NSUInteger)from, (NSUInteger)(to - from));
		fz_ui_story_go(t, y);
	FZ_UI_QUIET
}

// A list whose rows are pressed, not only selected.
@interface FZUIItems : NSTableView
@property(nonatomic, strong) NSColor *ink;
@end
@implementation FZUIItems
- (void)tell:(int)on {
	fz_ui_go_form_click(fz_ui_form_id(self.window), (int)self.tag, on, fz_ui_form_cause(self.window));
}
- (void)pressed:(id)sender {
	if (self.clickedRow >= 0) [self tell:1];
}
// The selected row shows when the keyboard gets here. Not for a click, which means the row under it.
- (BOOL)becomeFirstResponder {
	if (![super becomeFirstResponder]) return NO;
	if (self.selectedRow >= 0 && NSApp.currentEvent.type != NSEventTypeLeftMouseDown) [self scrollRowToVisible:self.selectedRow];
	return YES;
}
- (void)keyDown:(NSEvent *)e {
	NSString *s = e.charactersIgnoringModifiers;
	NSEventModifierFlags held = e.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagOption | NSEventModifierFlagControl);
	switch (held || !s.length ? 0 : [s characterAtIndex:0]) {
	case NSCarriageReturnCharacter:
	case NSEnterCharacter:
	case ' ':
		[self tell:1];
		return;
	case NSDeleteCharacter:
	case NSDeleteFunctionKey:
		[self tell:0];
		return;
	case 0x1B:
		[self.window cancelOperation:self];
		return;
	}
	[super keyDown:e];
}
@end

@interface FZUIItem : NSTableCellView
@property(nonatomic, strong) NSTextField *when, *meta;
@property(nonatomic, strong) NSColor *ink;
@property(nonatomic) BOOL dim;
@end
@implementation FZUIItem
// AppKit turns only its own colours over on the highlight of a selected row.
- (void)recolour {
	BOOL lit = self.backgroundStyle == NSBackgroundStyleEmphasized;
	NSColor *on = NSColor.alternateSelectedControlTextColor;
	self.when.textColor = self.meta.textColor = lit ? on : self.ink;
	self.textField.textColor = lit ? on : self.dim ? NSColor.tertiaryLabelColor : NSColor.labelColor;
}
- (void)setBackgroundStyle:(NSBackgroundStyle)style {
	[super setBackgroundStyle:style];
	[self recolour];
}
@end

static NSTextField *fz_ui_item_label(NSView *in) {
	NSTextField *l = [NSTextField labelWithString:@""];
	l.font = fz_ui_form_font(NO);
	l.lineBreakMode = NSLineBreakByTruncatingTail;
	l.translatesAutoresizingMaskIntoConstraints = NO;
	l.accessibilityElement = NO; // the row says it all
	[in addSubview:l];
	return l;
}

NSView *fz_ui_items_new(int ctl, const fz_ui_pair *ink, id<NSTableViewDataSource, NSTableViewDelegate> owner) {
	FZUIItems *t = [FZUIItems new];
	t.ink = ink ? fz_ui_ink(ink->light, ink->dark) : NSColor.labelColor;
	NSTableColumn *c = [[NSTableColumn alloc] initWithIdentifier:@"row"];
	c.resizingMask = NSTableColumnAutoresizingMask;
	[t addTableColumn:c];
	NSFont *font = fz_ui_form_font(NO);
	t.headerView = nil;
	t.style = NSTableViewStylePlain;
	t.rowHeight = 2 * ceil(font.ascender - font.descender + font.leading) + 14;
	t.intercellSpacing = NSZeroSize;
	t.allowsEmptySelection = YES;
	t.allowsTypeSelect = NO; // Space opens a row
	t.columnAutoresizingStyle = NSTableViewLastColumnOnlyAutoresizingStyle;
	t.tag = ctl;
	t.dataSource = owner;
	t.delegate = owner;
	t.target = t;
	t.action = @selector(pressed:);
	NSScrollView *s = [NSScrollView new];
	s.hasVerticalScroller = YES;
	s.scrollerStyle = NSScrollerStyleOverlay;
	s.autohidesScrollers = YES;
	s.borderType = NSBezelBorder;
	s.documentView = t;
	return s;
}

BOOL fz_ui_is_items(NSTableView *t) { return [t isKindOfClass:FZUIItems.class]; }

NSView *fz_ui_items_cell(NSTableView *t, NSString *row) {
	FZUIItem *cell = [t makeViewWithIdentifier:@"item" owner:nil];
	if (!cell) {
		cell = [FZUIItem new];
		cell.identifier = @"item";
		cell.accessibilityElement = YES;
		cell.accessibilityRole = NSAccessibilityStaticTextRole;
		NSTextField *title = fz_ui_item_label(cell);
		cell.textField = title;
		cell.when = fz_ui_item_label(cell);
		cell.meta = fz_ui_item_label(cell);
		cell.ink = ((FZUIItems *)t).ink;
		[cell.when setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];
		[cell.when setContentHuggingPriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];
		[title setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
		[cell.meta setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
		[NSLayoutConstraint activateConstraints:@[
			[title.leadingAnchor constraintEqualToAnchor:cell.leadingAnchor constant:6],
			[title.topAnchor constraintEqualToAnchor:cell.topAnchor constant:6],
			[cell.when.leadingAnchor constraintGreaterThanOrEqualToAnchor:title.trailingAnchor constant:8],
			[cell.when.trailingAnchor constraintEqualToAnchor:cell.trailingAnchor constant:-6],
			[cell.when.firstBaselineAnchor constraintEqualToAnchor:title.firstBaselineAnchor],
			[cell.meta.leadingAnchor constraintEqualToAnchor:title.leadingAnchor],
			[cell.meta.trailingAnchor constraintEqualToAnchor:cell.trailingAnchor constant:-6],
			[cell.meta.topAnchor constraintEqualToAnchor:title.bottomAnchor],
		]];
	}
	NSArray<NSString *> *f = [row componentsSeparatedByString:@"\x1f"];
	if (f.count < 5) return cell;
	cell.textField.stringValue = f[0];
	cell.when.stringValue = f[1];
	cell.meta.stringValue = f[2];
	cell.accessibilityLabel = f[3];
	cell.dim = f[4].length > 0;
	[cell recolour];
	return cell;
}
