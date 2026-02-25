package gpu

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/weatherman/dgx-manager/internal/ssh"
	"github.com/weatherman/dgx-manager/pkg/types"
)

// Monitor handles GPU status monitoring
type Monitor struct {
	sshClient *ssh.Client
}

// NewMonitor creates a new GPU monitor
func NewMonitor(sshClient *ssh.Client) *Monitor {
	return &Monitor{
		sshClient: sshClient,
	}
}

// GetStatus retrieves GPU status information
func (m *Monitor) GetStatus() ([]types.GPUInfo, error) {
	// Run nvidia-smi command
	output, err := m.sshClient.Execute("nvidia-smi --query-gpu=index,name,memory.used,memory.total,utilization.gpu,temperature.gpu --format=csv,noheader,nounits")
	if err != nil {
		return nil, fmt.Errorf("failed to query GPU: %w", err)
	}

	gpus, err := m.parseNvidiaSMI(output)
	if err != nil {
		return nil, err
	}

	// Get processes for each GPU
	for i := range gpus {
		processes, err := m.getGPUProcesses(gpus[i].ID)
		if err != nil {
			fmt.Printf("Warning: Failed to get processes for GPU %d: %v\n", gpus[i].ID, err)
		} else {
			gpus[i].Processes = processes
		}
	}

	return gpus, nil
}

// GetStatusText retrieves formatted GPU status as plain text
func (m *Monitor) GetStatusText() (string, error) {
	output, err := m.sshClient.Execute("nvidia-smi")
	if err != nil {
		return "", fmt.Errorf("failed to get GPU status: %w", err)
	}
	return output, nil
}

// parseNvidiaSMI parses nvidia-smi CSV output
func (m *Monitor) parseNvidiaSMI(output string) ([]types.GPUInfo, error) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	gpus := make([]types.GPUInfo, 0, len(lines))

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		fields := strings.Split(line, ",")
		if len(fields) < 6 {
			continue
		}

		id, err := strconv.Atoi(strings.TrimSpace(fields[0]))
		if err != nil {
			continue
		}

		gpu := types.GPUInfo{
			ID:          id,
			Name:        strings.TrimSpace(fields[1]),
			MemoryUsed:  strings.TrimSpace(fields[2]) + " MiB",
			MemoryTotal: strings.TrimSpace(fields[3]) + " MiB",
			Utilization: strings.TrimSpace(fields[4]) + "%",
			Temperature: strings.TrimSpace(fields[5]) + "°C",
		}

		gpus = append(gpus, gpu)
	}

	return gpus, nil
}

// getGPUProcesses retrieves processes running on a specific GPU
func (m *Monitor) getGPUProcesses(gpuID int) ([]types.GPUProcess, error) {
	cmd := fmt.Sprintf("nvidia-smi --query-compute-apps=pid,process_name,used_memory --format=csv,noheader,nounits --id=%d", gpuID)
	output, err := m.sshClient.Execute(cmd)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(strings.TrimSpace(output), "\n")
	processes := make([]types.GPUProcess, 0)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		fields := strings.Split(line, ",")
		if len(fields) < 3 {
			continue
		}

		pid, err := strconv.Atoi(strings.TrimSpace(fields[0]))
		if err != nil {
			continue
		}

		process := types.GPUProcess{
			PID:         pid,
			Name:        strings.TrimSpace(fields[1]),
			MemoryUsage: strings.TrimSpace(fields[2]) + " MiB",
		}

		processes = append(processes, process)
	}

	return processes, nil
}

// GetGPUCount returns the number of GPUs
func (m *Monitor) GetGPUCount() (int, error) {
	output, err := m.sshClient.Execute("nvidia-smi --query-gpu=count --format=csv,noheader")
	if err != nil {
		return 0, err
	}

	count, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		// If that fails, try counting the number of GPUs
		gpus, err := m.GetStatus()
		if err != nil {
			return 0, err
		}
		return len(gpus), nil
	}

	return count, nil
}

// WatchGPU monitors GPU usage in real-time
func (m *Monitor) WatchGPU(interval int) error {
	// Run nvidia-smi in watch mode (dmon for device monitoring)
	cmd := fmt.Sprintf("watch -n %d nvidia-smi", interval)
	output, err := m.sshClient.Execute(cmd)
	if err != nil {
		return fmt.Errorf("failed to watch GPU: %w", err)
	}

	fmt.Println(output)
	return nil
}

// FormatGPUStatus formats GPU information for display
func FormatGPUStatus(gpus []types.GPUInfo) string {
	var sb strings.Builder
	const tableInnerWidth = 81
	const processPIDColumnWidth = 6
	const processMemoryColumnWidth = 10

	formatRow := func(content string) string {
		if len([]rune(content)) > tableInnerWidth {
			content = truncateMiddle(content, tableInnerWidth)
		}
		return fmt.Sprintf("│ %-*s │\n", tableInnerWidth, content)
	}

	processPrefix := "     - PID "
	processNameColumnWidth := tableInnerWidth - len([]rune(processPrefix)) - processPIDColumnWidth - 1 - processMemoryColumnWidth - 1
	if processNameColumnWidth < 8 {
		processNameColumnWidth = 8
	}

	borderLine := "┌" + strings.Repeat("─", tableInnerWidth+2) + "┐\n"
	separatorLine := "├" + strings.Repeat("─", tableInnerWidth+2) + "┤\n"
	bottomLine := "└" + strings.Repeat("─", tableInnerWidth+2) + "┘\n"

	sb.WriteString(borderLine)
	sb.WriteString(formatRow("DGX GPU Status"))
	sb.WriteString(separatorLine)

	for _, gpu := range gpus {
		sb.WriteString(formatRow(fmt.Sprintf("GPU %d: %s", gpu.ID, gpu.Name)))
		sb.WriteString(formatRow(fmt.Sprintf("  Memory: %s / %s (Util: %s)     Temp: %s",
			gpu.MemoryUsed, gpu.MemoryTotal, gpu.Utilization, gpu.Temperature)))

		if len(gpu.Processes) > 0 {
			sb.WriteString(formatRow("  Processes:"))
			for _, proc := range gpu.Processes {
				procName := truncateMiddle(proc.Name, processNameColumnWidth)
				processLine := fmt.Sprintf("%s%-*d %-*s %*s",
					processPrefix,
					processPIDColumnWidth, proc.PID,
					processNameColumnWidth, procName,
					processMemoryColumnWidth, proc.MemoryUsage)
				sb.WriteString(formatRow(processLine))
			}
		}
		sb.WriteString(separatorLine)
	}

	sb.WriteString(bottomLine)

	return sb.String()
}

// truncateMiddle preserves the beginning and end with an ellipsis in the middle.
func truncateMiddle(value string, maxWidth int) string {
	runes := []rune(value)
	if len(runes) <= maxWidth {
		return value
	}

	if maxWidth <= 3 {
		return string(runes[:maxWidth])
	}

	visibleChars := maxWidth - 3
	// Bias toward the suffix so we preserve more of the process tail.
	suffixLength := (visibleChars * 2) / 3
	prefixLength := visibleChars - suffixLength

	return string(runes[:prefixLength]) + "..." + string(runes[len(runes)-suffixLength:])
}

// ParseMemoryMiB extracts memory value in MiB from string like "1024 MiB"
func ParseMemoryMiB(memStr string) int {
	re := regexp.MustCompile(`(\d+)`)
	matches := re.FindStringSubmatch(memStr)
	if len(matches) > 1 {
		val, _ := strconv.Atoi(matches[1])
		return val
	}
	return 0
}
