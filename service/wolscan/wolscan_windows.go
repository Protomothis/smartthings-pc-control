package wolscan

import (
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/internal/systool"
)

// queryWoL asks PowerShell for every physical adapter's WoL state and
// returns its JSON output, with a warning for the status when the query
// failed.
//
// Per adapter, not one pipeline: Get-NetAdapterPowerManagement throws
// "A device attached to the system is not functioning" on some Realtek
// drivers, which used to fail the whole query and report WoL as off even
// though the adapter's advanced property "*WakeOnMagicPacket" is enabled.
// That property is the fallback (registry value 1 = enabled).
func queryWoL() (output []byte, warning string) {
	wolScript := `Get-NetAdapter -Physical | ForEach-Object {
  $n = $_.Name; $v = 0
  try { $pm = Get-NetAdapterPowerManagement -Name $n -ErrorAction Stop; $v = [int]$pm.WakeOnMagicPacket } catch { $v = -1 }
  if ($v -ne 2) {
    $p = Get-NetAdapterAdvancedProperty -Name $n -RegistryKeyword '*WakeOnMagicPacket' -ErrorAction SilentlyContinue
    if ($p) { if ([int]($p.RegistryValue | Select-Object -First 1) -eq 1) { $v = 2 } elseif ($v -lt 1) { $v = 1 } }
    elseif ($v -lt 0) { $v = 0 }
  }
  [pscustomobject]@{ MAC = $_.MacAddress; WakeOnMagicPacket = $v }
} | ConvertTo-Json -Compress`
	wolCmd := systool.Command(systool.PowerShell, "-NoProfile", "-Command", wolScript)
	wolOutput, wolErr := wolCmd.CombinedOutput()
	if wolErr != nil {
		logx.Printf("WoL PowerShell query failed: %v", wolErr)
		return wolOutput, "WoL status unavailable (requires admin privileges)"
	}
	return wolOutput, ""
}
