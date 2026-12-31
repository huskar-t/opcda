param($serverIP, $serverName, $user, $arch)
$ErrorActionPreference = 'Stop'
Add-Content "$env:windir\System32\drivers\etc\hosts" "$serverIP $serverName" -Encoding ascii
$probeOutput = & C:\dcom\opcda-dcom-probe.exe -host $serverIP
if ($LASTEXITCODE -ne 0) { throw "Pure Go DCOM resolver probe failed for $arch (exit $LASTEXITCODE)" }
$version = (($probeOutput -join [Environment]::NewLine) | ConvertFrom-Json).com_version
if ($null -eq $version -or $version.major -ne 5 -or $version.minor -lt 7) {
    throw "Unexpected DCOM version on the Windows test host"
}
Write-Host "Pure Go DCOM resolver probe passed for $arch (COM $($version.major).$($version.minor))"
$proc = Start-Process msiexec.exe -ArgumentList '/i C:\dcom\core.msi /qn /norestart /l*v C:\core.log' -Wait -PassThru
if ($proc.ExitCode -ne 0) {
    Get-Content C:\core.log -Tail 30
    throw "Client OPC Core installation failed $($proc.ExitCode)"
}
$env:OPCDA_TEST_REMOTE_HOST = $serverIP
$env:OPCDA_TEST_SIGNALS = 'C:\signals'
C:\dcom\opcda-com.exe '-test.v'
if ($LASTEXITCODE -ne 0) { throw 'COM tests failed' }

$failed = $false
foreach ($auth in 'none','default') {
    Write-Host "Testing $arch DCOM with $auth authentication"
    $env:OPCDA_TEST_AUTH = $auth
    $env:OPCDA_TEST_LOG = "C:\Windows\Temp\$arch-$auth.log"
    $testArgs = @('-test.v', '-test.timeout=4m')
    if ($auth -eq 'none') { $testArgs += '-test.run=^TestRemoteDCOM$' }
    C:\dcom\opcda-netonly.exe $user $serverName C:\dcom\opcda-client.exe @testArgs
    $code = $LASTEXITCODE
    $log = if (Test-Path $env:OPCDA_TEST_LOG) { Get-Content $env:OPCDA_TEST_LOG }
    $log
    $passed = @($log -match '^--- PASS: ').Count
    Write-Host "$arch $auth passed $passed top-level tests"
    $unexpectedSkips = @($log -match '^\s*--- SKIP: ')
    if ($auth -eq 'default') {
        # This test requires the pure Go backend, which this suite does not enable.
        $unexpectedSkips = @($unexpectedSkips -cnotmatch '^--- SKIP: TestPureBackendSessionLifecycle \(')
    }
    if ($unexpectedSkips.Count -gt 0) {
        Write-Host "Unexpected skipped tests: $($unexpectedSkips -join ', ')"
    }
    if ($code -ne 0 -or !($log -match '^--- PASS: TestRemoteDCOM ') -or $unexpectedSkips.Count -gt 0) {
        Write-Host "DCOM test failed for $arch with $auth authentication (exit $code)"
        $failed = $true
    }
}
if ($failed) { throw 'Remote DCOM checks failed' }

Remove-Item Env:OPCDA_TEST_LOG
foreach ($example in Get-ChildItem C:\dcom\opcda-example-*.exe) {
    Write-Host "Running $($example.Name) on $serverIP"
    C:\dcom\opcda-netonly.exe $user $serverName $example.FullName -host $serverIP
    if ($LASTEXITCODE -ne 0) { throw "$($example.Name) failed" }
}
