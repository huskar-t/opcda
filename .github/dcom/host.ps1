$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$started = Get-Date
$client = 'opc-client'
$image = 'mcr.microsoft.com/windows/servercore:ltsc2022'
$user = 'OpcTest'
$password = 'Aa1!' + [guid]::NewGuid().ToString('N').Substring(0, 24)
Write-Host "::add-mask::$password"
$files = New-Item -ItemType Directory -Path "$env:RUNNER_TEMP\dcom"
$signals = New-Item -ItemType Directory -Path "$env:RUNNER_TEMP\dcom-signals"
Copy-Item "$env:RUNNER_TEMP\opcda-*.exe","$PSScriptRoot\client.ps1" $files

function Get-Installer($name, $path, $digest) {
    $base = 'https://github.com/huskar-t/opcdatest/releases/download/simulation'
    Invoke-WebRequest "$base/$name" -OutFile $path
    if ((Get-FileHash $path).Hash -ne $digest) { throw "Checksum mismatch for $name" }
}

# The runner can start a job before Docker's named pipe is listening.
Start-Service docker
$deadline = (Get-Date).AddSeconds(60)
while (!(Test-Path '\\.\pipe\docker_engine')) {
    if ((Get-Date) -ge $deadline) { throw 'Docker engine did not start' }
    Start-Sleep -Seconds 2
}
docker version
docker run --detach --isolation=process --name $client --hostname $client --user ContainerAdministrator --volume "$($files.FullName):C:\dcom:ro" --volume "$($signals.FullName):C:\signals" $image powershell -NoProfile -Command 'Start-Sleep -Seconds 900'
try {
    $net = (docker inspect $client | ConvertFrom-Json)[0].NetworkSettings.Networks.nat
    if (!$net.IPAddress -or !$net.Gateway) { throw 'Missing Docker NAT endpoint' }
    $serverIP = $net.Gateway
    $clientIP = $net.IPAddress
    Write-Host "DCOM client $clientIP -> host $serverIP"
    New-NetFirewallRule -DisplayName 'OPC test RPC' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 135,445,'49152-65535' -RemoteAddress $clientIP | Out-Null
    Add-Content "$env:windir\System32\drivers\etc\hosts" "$clientIP $client" -Encoding ascii
    New-LocalUser -Name $user -Password (ConvertTo-SecureString $password -AsPlainText -Force) | Out-Null
    Add-LocalGroupMember -Group 'Distributed COM Users' -Member $user

    Get-Installer 'OPC.Core.Components.Redistributable.x64.3.00.108.msi' "$files\core.msi" 'd3ba2f2614f698f86889d88cd7174b761e5ed5f3898d03e99d1ac3b7414140cd'
    Get-Installer 'MatrikonOPCSimulation.exe' "$env:RUNNER_TEMP\sim.exe" 'b62eea74638bbce46199fe78594fa33887b087672c82cdabfa8b037d565c0cd1'
    $proc = Start-Process msiexec.exe -ArgumentList "/i $files\core.msi /qn /norestart" -Wait -PassThru
    if ($proc.ExitCode -ne 0) { throw "Host OPC Core installation failed $($proc.ExitCode)" }
    $proc = Start-Process "$env:RUNNER_TEMP\sim.exe" -ArgumentList '/S' -Wait -PassThru
    if ($proc.ExitCode -ne 0) { throw "Matrikon installation failed $($proc.ExitCode)" }

    # Only the disposable runner is changed. Keep local access and remove
    # remote access for ANONYMOUS LOGON if granted by the image.
    $ole = 'HKLM:\SOFTWARE\Microsoft\Ole'
    $acl = [System.Security.AccessControl.RawSecurityDescriptor]::new((Get-ItemProperty $ole).MachineAccessRestriction, 0)
    foreach ($ace in $acl.DiscretionaryAcl) {
        if ($ace.AceType -eq 'AccessAllowed' -and $ace.SecurityIdentifier.Value -eq 'S-1-5-7') {
            $ace.AccessMask = $ace.AccessMask -band (-bnot 4)
        }
    }
    $bytes = [byte[]]::new($acl.BinaryLength)
    $acl.GetBinaryForm($bytes, 0)
    Set-ItemProperty $ole -Name MachineAccessRestriction -Value $bytes
    Restart-Service OpcEnum
    # Match the aliases used by the local read/write, array and property tests.
    $sim = 'MatrikonOPC Server for Simulation and Testing'
    Stop-Service $sim
    $options = 'HKLM\SOFTWARE\WOW6432Node\Classes\CLSID\{F8582CF4-88FB-11D0-B850-00C0F0104305}\Options'
    $aliasFile = "$env:PUBLIC\opcda-alias.xml"
    Copy-Item "$PSScriptRoot\..\workflows\alias.xml" $aliasFile
    reg.exe add $options /v DefaultConfig /t REG_SZ /d $aliasFile /f
    reg.exe add $options /v LoadOnStartup /t REG_SZ /d "1" /f
    reg.exe query $options /v DefaultConfig
    reg.exe query $options /v LoadOnStartup

    $sid = (Get-LocalUser $user).SID
    Start-Service $sim

    # Permit the temporary account to read remote registry keys it can read locally.
    $winreg = 'HKLM:\SYSTEM\CurrentControlSet\Control\SecurePipeServers\winreg'
    $rights = Get-Acl $winreg
    $rights.AddAccessRule([System.Security.AccessControl.RegistryAccessRule]::new($sid, 'ReadKey', 'Allow'))
    Set-Acl $winreg $rights
    Set-Service RemoteRegistry -StartupType Manual
    Restart-Service RemoteRegistry
    Get-Service *OPC* | Format-Table
    # Share the one-time password as raw ASCII on the read-only test mount.
    # Avoid shell pipeline encoding differences between pwsh and Windows PowerShell.
    [IO.File]::WriteAllText("$files\credential", $password, [Text.Encoding]::ASCII)
    # Accept a single restart request for this simulator on the disposable host.
    $restartJob = Start-Job -ArgumentList $signals.FullName,$sim -ScriptBlock {
        param($directory, $service)
        $ErrorActionPreference = 'Stop'
        $deadline = (Get-Date).AddMinutes(5)
        while (!(Test-Path "$directory\restart-request")) {
            if ((Get-Date) -ge $deadline) { throw 'No simulator restart requested' }
            Start-Sleep -Milliseconds 250
        }
        Restart-Service $service
        New-Item -ItemType File -Path "$directory\restart-complete" | Out-Null
        Write-Output 'Restarted Matrikon for the remote shutdown test'
    }
    docker exec $client powershell -NoProfile -ExecutionPolicy Bypass -File C:\dcom\client.ps1 $serverIP $env:COMPUTERNAME $user $env:CLIENT_ARCH
    Receive-Job $restartJob -Wait
} catch {
    foreach ($key in 'MachineAccessRestriction','MachineLaunchRestriction') {
        $data = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Ole').$key
        Write-Host $key ([System.Security.AccessControl.RawSecurityDescriptor]::new($data, 0)).GetSddlForm('Access')
    }
    Get-WinEvent -FilterHashtable @{LogName='Security';Id=4624,4625;StartTime=$started} -ErrorAction SilentlyContinue | ForEach-Object {
        $event = @{}
        foreach ($field in ([xml]$_.ToXml()).Event.EventData.Data) { $event[$field.Name] = $field.'#text' }
        if ($event.IpAddress -eq $clientIP -or $event.TargetUserName -eq $user) {
            Write-Host 'Network logon' $_.Id $event.TargetUserName $event.Status $event.SubStatus
        }
    }
    Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='Microsoft-Windows-DistributedCOM';StartTime=$started} -MaxEvents 8 -ErrorAction SilentlyContinue | Format-List Id,Message
    throw
} finally {
    if ($restartJob) {
        Remove-Job $restartJob -Force
    }
    Remove-Item "$files\credential" -ErrorAction SilentlyContinue
    docker rm -f $client
}
