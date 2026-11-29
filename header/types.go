package header

// FrameType is frame_type (6.8.2).
type FrameType uint8

// Frame types.
const (
	KeyFrame       FrameType = 0
	InterFrame     FrameType = 1
	IntraOnlyFrame FrameType = 2
	SwitchFrame    FrameType = 3
)

// Reference frame names (spec 3).
const (
	IntraFrame   = 0
	LastFrame    = 1
	Last2Frame   = 2
	Last3Frame   = 3
	GoldenFrame  = 4
	BwdrefFrame  = 5
	Altref2Frame = 6
	AltrefFrame  = 7
)

// Constants of the frame header.
const (
	RefsPerFrame      = 7
	TotalRefsPerFrame = 8
	NumRefFrames      = 8
	MaxSegments       = 8
	SegLvlMax         = 8
	SegLvlAltQ        = 0
	SegLvlRefFrame    = 5
	PrimaryRefNone    = 7
	MaxLoopFilter     = 63
	MaxTileWidth      = 4096
	MaxTileArea       = 4096 * 2304
	MaxTileRows       = 64
	MaxTileColsSpec   = 64
	SuperresNum       = 8
	SuperresDenomMin  = 9
	SuperresDenomBits = 3

	WarpedModelPrecBits = 16
)

// Interpolation filters.
const (
	EightTap   = 0
	Smooth     = 1
	Sharp      = 2
	Bilinear   = 3
	Switchable = 4
)

// Loop restoration types (FrameRestorationType values).
const (
	RestoreNone       = 0
	RestoreWiener     = 1
	RestoreSgrproj    = 2
	RestoreSwitchable = 3
)

// TxMode values.
const (
	Only4x4       = 0
	TxModeLargest = 1
	TxModeSelect  = 2
)

// Global motion types.
const (
	Identity    = 0
	Translation = 1
	RotZoom     = 2
	Affine      = 3
)

// TileInfo is tile_info() (5.9.15).
type TileInfo struct {
	Uniform             bool
	Cols, Rows          int
	ColsLog2, RowsLog2  int
	MiColStarts         []int // length Cols+1
	MiRowStarts         []int // length Rows+1
	ContextUpdateTileID int
	TileSizeBytes       int // 0 when there is a single tile
}

// NumTiles returns TileCols * TileRows.
func (t *TileInfo) NumTiles() int { return t.Cols * t.Rows }

// Quant is quantization_params() (5.9.12).
type Quant struct {
	BaseQIdx      int
	DeltaQYDc     int
	DiffUVDelta   bool
	DeltaQUDc     int
	DeltaQUAc     int
	DeltaQVDc     int
	DeltaQVAc     int
	UsingQMatrix  bool
	QMY, QMU, QMV int
}

// Segmentation is segmentation_params() (5.9.14).
type Segmentation struct {
	Enabled         bool
	UpdateMap       bool
	TemporalUpdate  bool
	UpdateData      bool
	FeatureEnabled  [MaxSegments][SegLvlMax]bool
	FeatureData     [MaxSegments][SegLvlMax]int
	SegIDPreSkip    bool
	LastActiveSegID int
}

// DeltaQ is delta_q_params().
type DeltaQ struct {
	Present bool
	Res     int
}

// DeltaLF is delta_lf_params().
type DeltaLF struct {
	Present bool
	Res     int
	Multi   bool
}

// LoopFilter is loop_filter_params() (5.9.11).
type LoopFilter struct {
	Level        [4]int
	Sharpness    int
	DeltaEnabled bool
	DeltaUpdate  bool
	RefDeltas    [TotalRefsPerFrame]int
	ModeDeltas   [2]int
}

// CDEF is cdef_params() (5.9.19).
type CDEF struct {
	Damping       int
	Bits          int
	YPriStrength  [8]int
	YSecStrength  [8]int
	UVPriStrength [8]int
	UVSecStrength [8]int
}

// LR is lr_params() (5.9.20).
type LR struct {
	Type                [3]uint8 // FrameRestorationType per plane
	UsesLr              bool
	UsesChromaLr        bool
	UnitShift           int
	UVShift             int
	LoopRestorationSize [3]int
}

// GlobalMotion is global_motion_params() (5.9.24).
type GlobalMotion struct {
	Type   [TotalRefsPerFrame]uint8
	Params [TotalRefsPerFrame][6]int32
}

func identityGM() (g GlobalMotion) {
	for ref := LastFrame; ref <= AltrefFrame; ref++ {
		g.Params[ref] = defaultGMParams
	}
	return g
}

var defaultGMParams = [6]int32{0, 0, 1 << WarpedModelPrecBits, 0, 0, 1 << WarpedModelPrecBits}

// FilmGrain is film_grain_params() (5.9.30).
type FilmGrain struct {
	ApplyGrain            bool
	GrainSeed             uint16
	UpdateGrain           bool
	FilmGrainParamsRefIdx uint8
	NumYPoints            uint8
	PointYValue           [14]uint8
	PointYScaling         [14]uint8
	ChromaScalingFromLuma bool
	NumCbPoints           uint8
	PointCbValue          [10]uint8
	PointCbScaling        [10]uint8
	NumCrPoints           uint8
	PointCrValue          [10]uint8
	PointCrScaling        [10]uint8
	GrainScalingMinus8    uint8
	ArCoeffLag            uint8
	ArCoeffsYPlus128      [24]uint8
	ArCoeffsCbPlus128     [25]uint8
	ArCoeffsCrPlus128     [25]uint8
	ArCoeffShiftMinus6    uint8
	GrainScaleShift       uint8
	CbMult                uint8
	CbLumaMult            uint8
	CbOffset              uint16
	CrMult                uint8
	CrLumaMult            uint8
	CrOffset              uint16
	OverlapFlag           bool
	ClipToRestrictedRange bool
}

// FrameHeader is the result of uncompressed_header() (5.9.2) with the values
// the spec derives from it.
type FrameHeader struct {
	ShowExistingFrame bool
	FrameToShowMapIdx int
	DisplayFrameID    uint32

	FrameType               FrameType
	FrameIsIntra            bool
	ShowFrame               bool
	ShowableFrame           bool
	ErrorResilientMode      bool
	DisableCdfUpdate        bool
	AllowScreenContentTools bool
	ForceIntegerMV          bool
	CurrentFrameID          uint32
	FrameSizeOverrideFlag   bool
	OrderHint               uint32
	PrimaryRefFrame         int

	FramePresentationTime uint32
	// BufferRemovalTime[i] is valid when BufferRemovalTimePresent[i].
	BufferRemovalTimeFlag    bool
	BufferRemovalTimePresent []bool
	BufferRemovalTime        []uint32

	RefreshFrameFlags uint8
	// RefOrderHintRead[i] is ref_order_hint[i] when RefOrderHintsPresent.
	RefOrderHintsPresent bool
	RefOrderHintRead     [NumRefFrames]uint32

	AllowHighPrecisionMV bool
	UseRefFrameMvs       bool
	AllowIntrabc         bool

	FrameRefsShortSignaling    bool
	LastFrameIdx, GoldFrameIdx int
	RefFrameIdx                [RefsPerFrame]int
	DeltaFrameIDMinus1         [RefsPerFrame]uint32

	FrameWidth, FrameHeight     int
	UpscaledWidth               int
	RenderWidth, RenderHeight   int
	RenderAndFrameSizeDifferent bool
	UseSuperres                 bool
	SuperresDenom               int
	FoundRef                    bool
	MiCols, MiRows              int

	InterpolationFilter      int
	IsFilterSwitchable       bool
	IsMotionModeSwitchable   bool
	DisableFrameEndUpdateCdf bool

	Tile          TileInfo
	Quant         Quant
	Seg           Segmentation
	DeltaQ        DeltaQ
	DeltaLF       DeltaLF
	CodedLossless bool
	AllLossless   bool
	LosslessArray [MaxSegments]bool
	SegQMLevel    [3][MaxSegments]int
	LF            LoopFilter
	Cdef          CDEF
	Lr            LR

	TxMode            int
	ReferenceSelect   bool
	SkipModeAllowed   bool
	SkipModePresent   bool
	SkipModeFrame     [2]int
	AllowWarpedMotion bool
	ReducedTxSet      bool
	GM                GlobalMotion
	FilmGrain         FilmGrain

	// OrderHints[ref] is the order hint of each reference frame name
	// (LAST_FRAME..ALTREF_FRAME) and RefFrameSignBias its sign bias.
	OrderHints       [TotalRefsPerFrame]uint32
	RefFrameSignBias [TotalRefsPerFrame]bool

	// HeaderBits is the position, in bits from the start of the OBU
	// payload, right after the last syntax element of uncompressed_header()
	// (before byte_alignment()). HeaderBytes is the length in bytes after
	// byte_alignment(), the offset where a tile group starts in an
	// OBU_FRAME.
	HeaderBits  uint64
	HeaderBytes int
}

// TileData locates the data of one tile inside the OBU payload.
type TileData struct {
	TileNum int
	Offset  int
	Size    int
}

// TileGroup is tile_group_obu() (5.11.1) with the tile data located.
type TileGroup struct {
	StartAndEndPresent bool
	Start, End         int
	Tiles              []TileData
	// LastOfFrame is true when End is the last tile of the frame.
	LastOfFrame bool
}
