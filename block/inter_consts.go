package block

// Inter prediction syntax constants (spec section 3 and 6.10.22).

// Inter modes: the YMode values 14..25.
const (
	NEARESTMV         = 14
	NEARMV            = 15
	GLOBALMV          = 16
	NEWMV             = 17
	NEAREST_NEARESTMV = 18
	NEAR_NEARMV       = 19
	NEAREST_NEWMV     = 20
	NEW_NEARESTMV     = 21
	NEAR_NEWMV        = 22
	NEW_NEARMV        = 23
	GLOBAL_GLOBALMV   = 24
	NEW_NEWMV         = 25
)

// Reference frame names, with NONE for an unused second reference.
const (
	refNone = -1
)

// Motion modes.
const (
	motionSimple    = 0
	motionObmc      = 1
	motionLocalWarp = 2
)

// Compound types.
const (
	compoundWedge    = 0
	compoundDiffwtd  = 1
	compoundAverage  = 2
	compoundIntra    = 3
	compoundDistance = 4
)

const (
	unidirCompReference = 0

	segLvlRefFrame = 5
	segLvlGlobalMv = 7

	mvBorder         = 128
	refCatLevel      = 640
	maxRefMvStack    = 8
	maxFrameDistance = 31
	maxOffsetWidth   = 8
	maxOffsetHeight  = 0
	refMvsLimit      = (1 << 12) - 1
	lsSamplesMax     = 8
	maxVarTxDepth    = 2
	compNewMvCtxs    = 5
	intrabcDelayPx   = 256
	refScaleShift    = 14
	mfmvStackSize    = 3

	// invalidMv marks a hole of the motion field.
	invalidMv = -1 << 15
)

var compoundModeCtxMap = [3][compNewMvCtxs]int{
	{0, 1, 1, 1, 1},
	{1, 2, 3, 4, 4},
	{4, 4, 5, 6, 7},
}

var divMult = [32]int{
	0, 16384, 8192, 5461, 4096, 3276, 2730, 2340, 2048, 1820, 1638,
	1489, 1365, 1260, 1170, 1092, 1024, 963, 910, 862, 819, 780,
	744, 712, 682, 655, 630, 606, 585, 564, 546, 528,
}

// hasNewMv is has_newmv (7.10.2.9).
func hasNewMv(mode int) bool {
	switch mode {
	case NEWMV, NEW_NEWMV, NEAR_NEWMV, NEW_NEARMV, NEAREST_NEWMV, NEW_NEARESTMV:
		return true
	}
	return false
}

// hasNearMv is has_nearmv (5.11.23).
func hasNearMv(mode int) bool {
	return mode == NEARMV || mode == NEAR_NEARMV || mode == NEAR_NEWMV || mode == NEW_NEARMV
}

// getMode is get_mode (5.11.30).
func getMode(yMode, refList int) int {
	if refList == 0 {
		switch {
		case yMode < NEAREST_NEARESTMV:
			return yMode
		case yMode == NEW_NEWMV || yMode == NEW_NEARESTMV || yMode == NEW_NEARMV:
			return NEWMV
		case yMode == NEAREST_NEARESTMV || yMode == NEAREST_NEWMV:
			return NEARESTMV
		case yMode == NEAR_NEARMV || yMode == NEAR_NEWMV:
			return NEARMV
		}
		return GLOBALMV
	}
	switch {
	case yMode == NEW_NEWMV || yMode == NEAREST_NEWMV || yMode == NEAR_NEWMV:
		return NEWMV
	case yMode == NEAREST_NEARESTMV || yMode == NEW_NEARESTMV:
		return NEARESTMV
	case yMode == NEAR_NEARMV || yMode == NEW_NEARMV:
		return NEARMV
	}
	return GLOBALMV
}
