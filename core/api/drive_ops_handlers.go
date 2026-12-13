package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
)

// DefaultMountVolumeName 生成 V2.2 默认本地挂载磁盘标识格式：「XX 网盘 - 4 位大写随机码」（D-021）。
func DefaultMountVolumeName(driverName string) string {
	base := strings.TrimSpace(friendlyDriverTitle(driverName))
	if base == "" {
		base = "云盘"
	}
	hexCode, err := randomHex(2)
	if err != nil || len(hexCode) < 4 {
		hexCode = "0000"
	} else {
		hexCode = strings.ToUpper(hexCode[:4])
	}
	return fmt.Sprintf("%s - %s", base, hexCode)
}

// ValidateVolumeName 校验自定义本地挂载盘名称，禁止空串、超长、控制字符与非法文件卷标字符。
func ValidateVolumeName(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", fmt.Errorf("本地挂载盘名称不能为空")
	}
	if utf8.RuneCountInString(cleaned) > 64 {
		return "", fmt.Errorf("本地挂载盘名称不能超过 64 个字符")
	}
	for _, r := range cleaned {
		if unicode.IsControl(r) || strings.ContainsRune(`\/:*?"<>|`, r) {
			return "", fmt.Errorf("本地挂载盘名称包含非法字符 %q", r)
		}
	}
	return cleaned, nil
}

// DriveEntryStatDTO 描述单盘文件或目录的统一属性详情及所属盘实时操作权限（GET /api/drives/{id}/stat）。
type DriveEntryStatDTO struct {
	DriveID      string              `json:"drive_id"`
	DriveName    string              `json:"drive_name"`
	Name         string              `json:"name"`
	Path         string              `json:"path"`
	Size         int64               `json:"size"`
	ModTime      int64               `json:"mod_time"`
	IsDir        bool                `json:"is_dir"`
	Category     string              `json:"category"`
	Hash         string              `json:"hash,omitempty"`
	InCryptScope bool                `json:"in_crypt_scope"`
	ItemCount    int                 `json:"item_count,omitempty"`
	FolderCount  int                 `json:"folder_count,omitempty"`
	FileCount    int                 `json:"file_count,omitempty"`
	TotalSize    int64               `json:"total_size,omitempty"`
	DeepComputed bool                `json:"deep_computed"`
	Permissions  DrivePermissionsDTO `json:"permissions"`
}

func readOnlyDrivePermissions(reason string) DrivePermissionsDTO {
	if strings.TrimSpace(reason) == "" {
		reason = "当前网盘处于只读状态"
	}
	return DrivePermissionsDTO{
		CanMkdir:          false,
		CanCreateFile:     false,
		CanRename:         false,
		CanMove:           false,
		CanCopy:           false,
		CanDelete:         false,
		CanUpload:         false,
		DeleteGateEnabled: false,
		ReadOnlyReason:    reason,
	}
}

func (s *Server) fillDrivePermissionsAndVolume(ctx context.Context, acc store.Account, m store.Mount, dto *DriveEntityDTO) {
	if dto == nil {
		return
	}
	volName := strings.TrimSpace(m.VolumeName)
	if volName == "" {
		volName = strings.TrimSpace(acc.Label)
	}
	if volName == "" {
		volName = DefaultMountVolumeName(acc.Driver)
	}
	dto.VolumeName = volName

	if m.ReadOnly {
		dto.Permissions = readOnlyDrivePermissions("该网盘已开启只读模式，可在网盘设置中关闭后进行编辑")
		return
	}
	allowDel := s.isVFSDeleteAllowed(ctx)
	dto.Permissions = DrivePermissionsDTO{
		CanMkdir:          true,
		CanCreateFile:     true,
		CanRename:         true,
		CanMove:           true,
		CanCopy:           true,
		CanDelete:         allowDel,
		CanUpload:         true,
		DeleteGateEnabled: allowDel,
	}
}

func (s *Server) applyLiveVolumeRename(ctx context.Context, m store.Mount) error {
	if s.cfg.Platform == nil || strings.TrimSpace(m.Letter) == "" || strings.TrimSpace(m.VolumeName) == "" {
		return nil
	}
	if renamer, ok := s.cfg.Platform.(platform.VolumeRenamer); ok {
		return renamer.RenameVolume(ctx, m.Letter, m.VolumeName)
	}
	return nil
}

func (s *Server) handleVFSCreateFile(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "新建空白文件接口（S8-01）尚未实现")
}

func (s *Server) handleStatDriveEntry(w http.ResponseWriter, r *http.Request, driveID string) {
	writeJSONError(w, http.StatusNotImplemented, "文件属性查看接口（S8-01）尚未实现")
}

func (s *Server) handleRenameDriveVolume(w http.ResponseWriter, r *http.Request, driveID string) {
	writeJSONError(w, http.StatusNotImplemented, "挂载盘实时改名接口（S8-01）尚未实现")
}
