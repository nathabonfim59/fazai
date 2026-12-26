package winhud

import (
	"errors"
	"fmt"
)

// syncCapsule puts the model's view on screen in separate steps:
//
//   - update: the painter prepares a frame, measuring and rasterizing only when the view
//     changed (it also makes each button's hover tile);
//   - prepare: on a new frame only, the loop sizes its canvases (allocating only when a size
//     grows past what it already holds);
//   - paint: on a new frame only, pure composition into those canvases (painter.paint and
//     copies, no OS calls, no allocation, no state but their pixels);
//   - present: the windows' pixels and then their visibility.
//
// An unchanged view in the same place stops after the update's one comparison. A frame that
// cannot be prepared hides the capsule (never an older frame: a stale question, or one missing
// its Yolo marker) and stops the HUD.
func (l *hudLoop) syncCapsule() error {
	v := l.model.View()
	if err := l.followUser(v); err != nil {
		return errors.Join(err, l.hideAll())
	}
	l.dirty = false
	place := l.placeDirty
	l.placeDirty = false
	if l.painter == nil {
		return l.hideAll()
	}
	if p := &l.motion.pose; place && !p.Shown() && !p.Gone() {
		// On its way out where it no longer belongs: gone, so it can open in the new place.
		p.Land()
		l.motion.stop()
		if err := l.passive.want(false); err != nil {
			return errors.Join(err, l.hideAll())
		}
	}
	changed, err := l.painter.prepare(v, l.bounds)
	if err != nil {
		return errors.Join(fmt.Errorf("winhud: prepare the HUD: %w", err), l.hideAll())
	}
	f := l.painter.current()
	if f.Empty() {
		return errors.Join(l.dropTargets(), l.leave())
	}
	if !changed && !place && f == l.frame {
		return nil
	}
	if changed || l.frame == nil {
		if err := l.prepareCanvases(); err != nil {
			return errors.Join(err, l.hideAll())
		}
		if err := l.paintFrame(); err != nil {
			return errors.Join(err, l.hideAll())
		}
	}
	w, h := l.painter.size()
	x, y := l.sc.place(l.scr.work, w, h, l.settings.edge)
	l.aim(f, w, h, place && l.motion.pose.Shown())
	if err := l.present(f, x, y); err != nil {
		return errors.Join(err, l.hideAll())
	}
	return nil
}

// prepareCanvases sizes the capsule's canvas and one button cut per hover tile of the prepared
// frame, reusing their buffers.
func (l *hudLoop) prepareCanvases() error {
	if err := l.painter.fit(&l.rest); err != nil {
		return err
	}
	tiles := l.painter.tiles
	for len(l.cuts) < len(tiles) {
		l.cuts = append(l.cuts, canvas{})
	}
	for i := range tiles {
		if err := l.cuts[i].resize(tiles[i].at.w(), tiles[i].at.h()); err != nil {
			return err
		}
	}
	return nil
}

// paintFrame composes the prepared frame at rest and cuts each button from it. Pure: the
// canvases were sized by prepareCanvases.
func (l *hudLoop) paintFrame() error {
	if err := l.painter.paint(&l.rest, Target{}); err != nil {
		return err
	}
	opening := l.frame == nil
	if opening {
		l.motion.setReduced(l.plat.reducedMotion(), l.now())
	}
	l.motion.show(l.painter.current(), opening)
	l.painter.drawMark(&l.rest, l.motion.field, l.motion.tint.Color())
	for i := range l.painter.tiles {
		if l.painter.tiles[i].target.Action == ActionBody {
			l.cuts[i].touch() // the capsule's own window shows it
			continue
		}
		if err := l.cuts[i].copyRect(&l.rest, l.painter.tiles[i].at); err != nil {
			return err
		}
	}
	return nil
}

// present shows f with its top-left at device (x, y): buttons the frame no longer has go
// first, then every window gets its pixels, and only then do they become visible, so a window
// is never shown without its content. A button window that now stands for another button, or
// moved, is rebound: input meant for its earlier binding is void.
func (l *hudLoop) present(f *Frame, x, y int) error {
	tiles := l.painter.tiles
	for len(l.targets) < len(tiles) {
		if err := l.addTarget(); err != nil {
			return err
		}
	}
	for _, tg := range l.targets[len(tiles):] {
		l.retire(tg)
		if err := tg.want(false); err != nil {
			return err
		}
	}
	moved := l.frame == nil || x != l.ox || y != l.oy
	for i := range tiles {
		tg, tile := l.targets[i], &tiles[i]
		// Every pixel of the body is the same, so it is presented only to move or change size.
		tg.still = !moved && tg.inUse && tg.t == tile.target && tg.at == tile.at && tile.target.Action == ActionBody
		if moved || !tg.inUse || tg.t != tile.target || tg.at != tile.at {
			l.rebind(tg, tile.target, tile.at)
		}
	}
	l.frame, l.ox, l.oy = f, x, y
	if err := l.holdTargets(); err != nil {
		return err
	}
	if err := l.presentPose(); err != nil {
		return err
	}
	for _, tg := range l.targets[:len(tiles)] {
		if tg.still {
			continue
		}
		if err := l.presentTarget(tg); err != nil {
			return err
		}
	}
	if err := l.passive.want(true); err != nil {
		return err
	}
	return l.showTargets()
}

// presentTarget shows a button window's prepared pixels: its hover tile or its cut at rest.
func (l *hudLoop) presentTarget(tg *target) error {
	pix := &l.cuts[tg.index]
	if tg.hovered {
		pix = &l.painter.tiles[tg.index].pix
	}
	return tg.ops.present(pix, l.ox+tg.at.x0, l.oy+tg.at.y0)
}

// syncHover shows the hover the window procedures recorded: only the two button windows
// involved are presented, from prepared pixels. Hovering anywhere on an open capsule holds its
// dwell like the GTK HUD's hover.
func (l *hudLoop) syncHover() error {
	want := l.wantHover
	if want != nil && (!want.inUse || !l.ov.inputAllowed()) {
		want, l.wantHover = nil, nil
	}
	if want == l.hover {
		return nil
	}
	if old := l.hover; old != nil {
		old.hovered = false
		if old.inUse && old.t.Action != ActionBody {
			if err := l.presentTarget(old); err != nil {
				return err
			}
		}
	}
	l.hover = want
	if want != nil {
		want.hovered = true
		if want.t.Action != ActionBody {
			if err := l.presentTarget(want); err != nil {
				return err
			}
		}
	}
	l.model.Hover(want != nil)
	return nil
}

// addTarget makes one more button window, registered before it is ever shown.
func (l *hudLoop) addTarget() error {
	tg := &target{index: len(l.targets)}
	s, err := l.newSurface(roleInteractive, func(k pointerKind, x, y int, at uint32) { l.pointer(tg, k, x, y, at) })
	if err != nil {
		return err
	}
	tg.hudSurface = *s
	l.targets = append(l.targets, tg)
	return nil
}

// rebind points tg at button t in capsule rectangle at. The body takes no press that could land on
// something else, so it only follows the capsule: the pointer that holds the answer still does.
func (l *hudLoop) rebind(tg *target, t Target, at pxRect) {
	if tg.inUse && t.Action == ActionBody && tg.t == t {
		tg.at = at
		return
	}
	l.retire(tg)
	tg.t, tg.at, tg.inUse = t, at, true
}

// retire takes a button window out of use: input stamped until now is void, it no longer
// hovers, and a press or click on it is dropped.
func (l *hudLoop) retire(tg *target) {
	tg.inUse = false
	tg.since = l.plat.inputClock()
	if l.press.tg == tg {
		l.press = pressState{}
	}
	if l.click.tg == tg {
		l.click = pressState{}
	}
	if l.wantHover == tg {
		l.wantHover = nil
	}
	if tg.hovered {
		tg.hovered = false
		if l.hover == tg {
			l.hover = nil
			l.model.Hover(false)
		}
	}
}

// hideAll hides the capsule and its buttons at once.
func (l *hudLoop) hideAll() error {
	err := l.dropTargets()
	l.motion.pose.Hide()
	l.motion.pose.Land()
	if l.passive != nil {
		err = errors.Join(err, l.passive.want(false))
	}
	return err
}

// dropTargets hides the buttons and forgets the frame they belong to. When there is none it costs
// a few comparisons: no allocation, no OS call.
func (l *hudLoop) dropTargets() error {
	l.dropPageKeys()
	l.dropAnswerKeys()
	var err error
	for _, tg := range l.targets {
		if tg.inUse {
			l.retire(tg)
		}
		if e := tg.want(false); e != nil {
			err = errors.Join(err, e)
		}
	}
	l.frame = nil
	return err
}
