package sysruncFsGrpc

import (
	"encoding/json"
	"fmt"

	pb "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc/protocol"
)

type specialMountConfig struct {
	ContainerName string   `json:"containerName"`
	VolumeName    string   `json:"volumeName"`
	LayerPath     string   `json:"layerPath"`
	ImageRoot     string   `json:"imageRoot"`
	PodUID        string   `json:"podUID"`
	Paths         []string `json:"paths"`
}

func decodeSpecialMounts(raw string) (*pb.SpecialMountConfig, error) {
	if raw == "" {
		return nil, nil
	}
	var config specialMountConfig
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return nil, fmt.Errorf("decode special mounts: %w", err)
	}
	return &pb.SpecialMountConfig{
		ContainerName: config.ContainerName, VolumeName: config.VolumeName,
		LayerPath: config.LayerPath, ImageRoot: config.ImageRoot,
		PodUid: config.PodUID, Paths: config.Paths,
	}, nil
}

func encodeSpecialMounts(config *pb.SpecialMountConfig) (string, error) {
	if config == nil {
		return "", nil
	}
	raw, err := json.Marshal(specialMountConfig{
		ContainerName: config.ContainerName, VolumeName: config.VolumeName,
		LayerPath: config.LayerPath, ImageRoot: config.ImageRoot,
		PodUID: config.PodUid, Paths: config.Paths,
	})
	if err != nil {
		return "", fmt.Errorf("encode special mounts: %w", err)
	}
	return string(raw), nil
}
