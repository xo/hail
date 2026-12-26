package grid

// The interfaces in this file are the places for the images of a grid
// (ENABLE_IMAGES in C tmux). The package of the images implements them, and
// this package only calls them where grid.c and grid-view.c of tmux call a
// function of image-grid.c. A line outside a grid never has images.

// LineImages is the images of one line, which is struct image_line in C.
type LineImages interface {
	// Empty reports whether no image is left (image_grid_line_has_images).
	Empty() bool
}

// Images is the images of a grid, which is struct image_store in C. All
// coordinates count from the start of the history. A grid without images has a
// nil Images, and then none of these calls happen.
type Images interface {
	// FreeLine removes the images of a line that goes away
	// (image_grid_free_line). l has Images, and the grid sets it to nil after
	// the call.
	FreeLine(l *Line)
	// Overwrite removes what a write or an erase covers
	// (image_grid_overwrite).
	Overwrite(x, y, sx, sy int)
	// MoveCells moves the parts of images over n cells from x to dx in the line
	// y (image_grid_move_cells).
	MoveCells(dx, x, y, n int)
	// SaveLines takes the images away from the lines that a scroll is about to
	// move by n lines from y to dy (image_grid_save_lines). The result puts
	// them back at their new places (image_grid_restore_lines), and can be nil.
	SaveLines(dy, y, n int, scroll bool) (restore func())
	// DuplicateLines copies the images of n lines from y to the line dy of dst,
	// which can have a nil Images (image_grid_duplicate_lines).
	DuplicateLines(dst *Grid, dy, y, n int)
	// Free releases what is left when the grid goes away (image_grid_free).
	Free()
}

// hasImages reports whether the line has an image.
func (l *Line) hasImages() bool {
	return l.Images != nil && !l.Images.Empty()
}

// overwriteImages removes the images under an area.
func (g *Grid) overwriteImages(x, y, sx, sy int) {
	if g.Images != nil {
		g.Images.Overwrite(x, y, sx, sy)
	}
}

// saveImages keeps the images aside while move moves lines.
func (g *Grid) saveImages(dy, y, n int, scroll bool, move func()) {
	var restore func()
	if g.Images != nil && n > 0 {
		restore = g.Images.SaveLines(dy, y, n, scroll)
	}
	move()
	if restore != nil {
		restore()
	}
}
