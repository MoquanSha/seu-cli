param([Parameter(Mandatory=$true)][ValidateSet('messages','schedule','catalog')][string]$Action)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$processes = Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -match 'UniWeCom|comseucampus|数智东南' }
if (-not $processes) { @{state='client_not_running';error='数智东南客户端未运行'} | ConvertTo-Json -Compress; exit 1 }
$root = [System.Windows.Automation.AutomationElement]::RootElement
$window = $null
foreach ($p in $processes) {
  $cond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ProcessIdProperty, $p.Id)
  $candidate = $root.FindFirst([System.Windows.Automation.TreeScope]::Children, $cond)
  if ($candidate) { $window = $candidate; break }
}
if (-not $window) {
  try {
    $windows = $root.FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition)
    $window = $windows | Where-Object { $_.Current.Name -match '数智东南|UniWeCom' } | Select-Object -First 1
  } catch {}
}
if (-not $window) { @{state='client_not_running';error='未找到数智东南主窗口'} | ConvertTo-Json -Compress; exit 1 }
try { $nodes = $window.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition) }
catch { @{state='accessibility_denied';error='无法读取客户端辅助功能树，请检查 Windows UI 自动化权限'} | ConvertTo-Json -Compress; exit 1 }
$labels = @()
foreach ($node in $nodes) { if ($node.Current.Name) { $labels += [string]$node.Current.Name } }
$target = if ($Action -eq 'messages') {'消息'} elseif ($Action -eq 'schedule') {'日程'} else {'工作台'}
$selected = $false
foreach ($node in $nodes) { if ($node.Current.Name -eq $target) { try { $selected = $node.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern).Current.IsSelected } catch {}; if ($selected) { break } } }
$hasContent = if ($Action -eq 'messages') { $labels -contains '消息中心' -or @($nodes | Where-Object { $_.Current.ControlType -eq [System.Windows.Automation.ControlType]::ListItem }).Count -gt 0 } else { [bool]($labels | Where-Object { $_ -match '\d{4}年\d{1,2}月' }) }
if (-not ($selected -or $hasContent)) { $state = if ($Action -eq 'messages') {'switch_to_messages_tab'} elseif ($Action -eq 'schedule') {'switch_to_schedule_tab'} else {'switch_to_workbench_tab'}; @{state=$state;error="请先在数智东南中打开「$target」视图"} | ConvertTo-Json -Compress; exit 1 }
if ($Action -eq 'messages') {
  $rows = @()
  foreach ($node in $nodes) {
    if ($node.Current.ControlType -eq [System.Windows.Automation.ControlType]::ListItem) {
      $texts = @($node.Current.Name)
      try { foreach ($child in $node.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)) { if ($child.Current.Name) {$texts += [string]$child.Current.Name} } } catch {}
      $texts = @($texts | Where-Object { $_ } | Select-Object -Unique)
      if ($texts.Count) { $rows += @{title=$texts[0];preview=$(if($texts.Count -gt 1){$texts[1]}else{''});time=$(if($texts.Count -gt 2){$texts[2]}else{''})} }
    }
  }
  $notices = @($rows | Where-Object { $_.title -eq '消息中心' } | ForEach-Object { $_.preview })
  $notices += @($labels | Where-Object { $_ -match '通知|提醒' })
  @{state='ok';view='消息';conversations=$rows;notices=$notices} | ConvertTo-Json -Depth 8 -Compress
} elseif ($Action -eq 'schedule') {
  $month = $labels | Where-Object { $_ -match '\d{4}年\d{1,2}月' } | Select-Object -First 1
  $events = @()
  foreach ($node in $nodes) {
    if ($node.Current.ControlType -eq [System.Windows.Automation.ControlType]::ListItem) {
      $texts = @($node.Current.Name)
      try { foreach ($child in $node.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)) { if ($child.Current.Name) {$texts += [string]$child.Current.Name} } } catch {}
      $texts = @($texts | Where-Object { $_ } | Select-Object -Unique)
      if ($texts.Count) { $events += @{title=$texts[0];date=$(if($texts.Count -gt 1){$texts[1]}else{''});time=$(if($texts.Count -gt 2){$texts[2]}else{''});location=$(if($texts.Count -gt 3){$texts[3]}else{''})} }
    }
  }
  @{state='ok';view='日程';month=$month;events=$events} | ConvertTo-Json -Depth 8 -Compress
} else {
  $known = @('日常必备','出入校园','充值缴费','学业生活','教学科研','信息资源','党团组织','后勤医疗','迎新招生','我的奖勤助贷','其他')
  $categories = @($labels | Where-Object { $known -contains $_ } | Select-Object -Unique)
  $apps = @($nodes | Where-Object { $_.Current.ControlType -eq [System.Windows.Automation.ControlType]::ListItem -and $_.Current.Name } | ForEach-Object { @{name=$_.Current.Name} })
  @{state='ok';app='数智东南';apps=$apps;categories=$categories} | ConvertTo-Json -Depth 8 -Compress
}
