package tools

import "context"

func (r *Registry) openTarget(ctx context.Context, t openTarget) (string, error) {
	// The path starts with "/", so open reads it as neither an option nor a URL.
	err := r.runHelper(ctx, helper{tool: "open_file", argv: []string{openCommand, t.path}, timeout: helperTimeout,
		hint: "; check that an app is set for this kind of file"})
	if err != nil {
		return "", err
	}
	return "Opened " + t.path + " in its default app.", nil
}
