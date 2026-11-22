import { createClient, Code, ConnectError } from '@connectrpc/connect'
import { QRCodeSVG } from 'qrcode.react'
import { useCallback, useEffect, useReducer, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { WhatsAppService, type PairingEvent } from '@/gen/wasched/v1/whatsapp_pb'
import { errorMessage } from '@/lib/errors'
import {
  formatPairingCode,
  initialPairingState,
  isValidPhone,
  normalizePhone,
  pairingReducer,
} from '@/lib/pairing'
import { invalidate } from '@/lib/query'
import { transport } from '@/lib/transport'

const client = createClient(WhatsAppService, transport)

function pairingErrorMessage(err: unknown): string {
  const e = ConnectError.from(err)
  if (e.code === Code.FailedPrecondition || e.code === Code.AlreadyExists) {
    return 'A pairing is already in progress. Wait for it to finish (up to ~3 minutes) and try again.'
  }
  return errorMessage(err, 'Pairing failed')
}

/** Runs a pairing server stream; aborts on unmount or cancel. */
function usePairing() {
  const [state, dispatch] = useReducer(pairingReducer, initialPairingState)
  const abortRef = useRef<AbortController | null>(null)

  const cancel = useCallback(() => {
    abortRef.current?.abort()
    abortRef.current = null
  }, [])

  useEffect(() => cancel, [cancel])

  const run = useCallback(
    async (open: (signal: AbortSignal) => AsyncIterable<{ event?: PairingEvent }>) => {
      cancel()
      const ctrl = new AbortController()
      abortRef.current = ctrl
      dispatch({ type: 'start' })
      try {
        for await (const res of open(ctrl.signal)) {
          if (ctrl.signal.aborted) return
          dispatch({
            type: 'event',
            event: res.event?.event ?? { case: undefined },
          })
          if (res.event?.event.case === 'success') {
            toast.success('WhatsApp linked')
            void invalidate(WhatsAppService.method.getAccount)
          }
        }
      } catch (err) {
        if (ctrl.signal.aborted) return
        dispatch({ type: 'fail', message: pairingErrorMessage(err) })
      }
    },
    [cancel],
  )

  const reset = useCallback(() => {
    cancel()
    dispatch({ type: 'reset' })
  }, [cancel])

  return { state, run, reset }
}

type Run = ReturnType<typeof usePairing>

function QrCountdown({ seconds }: { seconds: number }) {
  // Mounted with key={code}, so each new QR restarts the countdown.
  const [end] = useState(() => Date.now() + seconds * 1000)
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 250)
    return () => clearInterval(id)
  }, [])
  const left = Math.max(0, (end - now) / 1000)
  const pct = seconds > 0 ? (left / seconds) * 100 : 0
  return (
    <div className="w-[264px]">
      <div
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={seconds}
        aria-valuenow={Math.ceil(left)}
        className="h-1.5 overflow-hidden rounded-full bg-muted"
      >
        <div
          className="h-full bg-primary transition-[width] duration-300"
          style={{ width: `${pct}%` }}
        />
      </div>
      <p className="mt-1 text-center text-xs text-muted-foreground">
        Expires in {Math.ceil(left)} s
      </p>
    </div>
  )
}

function ResultStates({ p, retry }: { p: Run; retry: () => void }) {
  const { state, reset } = p
  if (state.phase === 'success') {
    return (
      <Alert>
        <AlertTitle>Device linked</AlertTitle>
        <AlertDescription>Your WhatsApp account is now linked.</AlertDescription>
      </Alert>
    )
  }
  if (state.phase === 'timeout') {
    return (
      <div className="flex flex-col items-start gap-3">
        <p className="text-sm">QR expired. Pairing timed out.</p>
        <Button onClick={retry}>Try again</Button>
      </div>
    )
  }
  if (state.phase === 'error') {
    return (
      <div className="flex flex-col items-start gap-3">
        <p className="text-sm text-destructive">{state.message}</p>
        <div className="flex gap-2">
          <Button onClick={retry}>Try again</Button>
          <Button variant="outline" onClick={reset}>
            Back
          </Button>
        </div>
      </div>
    )
  }
  return null
}

function QrTab() {
  const p = usePairing()
  const { state } = p
  const start = () => void p.run((signal) => client.startPairing({}, { signal }))
  return (
    <div className="flex flex-col items-start gap-4">
      {state.phase === 'idle' && (
        <>
          <p className="text-sm text-muted-foreground">
            On your phone open WhatsApp, Linked devices, Link a device, then scan the QR code.
          </p>
          <Button onClick={start}>Start</Button>
        </>
      )}
      {state.phase === 'connecting' && (
        <>
          <p className="text-sm text-muted-foreground">Connecting, waiting for QR code...</p>
          <Button variant="outline" onClick={p.reset}>
            Cancel
          </Button>
        </>
      )}
      {state.phase === 'qr' && (
        <>
          <div className="rounded-lg bg-white p-3">
            <QRCodeSVG value={state.code} size={264} bgColor="#ffffff" fgColor="#000000" />
          </div>
          <QrCountdown key={state.code} seconds={state.timeoutSeconds} />
          <Button variant="outline" onClick={p.reset}>
            Cancel
          </Button>
        </>
      )}
      <ResultStates p={p} retry={start} />
    </div>
  )
}

function PhoneTab() {
  const p = usePairing()
  const { state } = p
  const [raw, setRaw] = useState('')
  const phone = normalizePhone(raw)
  const valid = isValidPhone(phone)
  const start = () => void p.run((signal) => client.startPhonePairing({ phone }, { signal }))
  return (
    <div className="flex flex-col items-start gap-4">
      {(state.phase === 'idle' || state.phase === 'connecting') && (
        <form
          className="flex w-full max-w-sm flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault()
            if (valid && state.phase === 'idle') start()
          }}
        >
          <Label htmlFor="pair-phone">Phone number</Label>
          <Input
            id="pair-phone"
            inputMode="numeric"
            autoComplete="off"
            placeholder="381601234567"
            value={raw}
            onChange={(e) => setRaw(e.target.value)}
            disabled={state.phase === 'connecting'}
          />
          <p className="text-xs text-muted-foreground">
            International format, country code without +, e.g. 381601234567
          </p>
          {state.phase === 'idle' ? (
            <Button type="submit" disabled={!valid} className="w-fit">
              Start
            </Button>
          ) : (
            <Button type="button" variant="outline" className="w-fit" onClick={p.reset}>
              Cancel
            </Button>
          )}
        </form>
      )}
      {state.phase === 'code' && (
        <>
          <div className="font-mono text-4xl font-semibold tracking-widest" data-testid="pair-code">
            {formatPairingCode(state.code)}
          </div>
          <p className="max-w-md text-sm text-muted-foreground">
            On your phone open WhatsApp, Linked devices, Link with phone number instead, then enter
            this code.
          </p>
          <Button variant="outline" onClick={p.reset}>
            Cancel
          </Button>
        </>
      )}
      <ResultStates p={p} retry={start} />
    </div>
  )
}

export function LinkDevice() {
  const [ack, setAck] = useState(false)
  return (
    <Card>
      <CardHeader>
        <CardTitle>Link WhatsApp</CardTitle>
        <CardDescription>Link your account as a companion device.</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-5">
        <Alert variant="destructive">
          <AlertTitle>Risk of account ban</AlertTitle>
          <AlertDescription>
            <ul className="list-disc pl-4">
              <li>Automated sending via an unofficial client can get the number banned.</li>
              <li>Do not send identical texts to many groups in quick succession.</li>
              <li>Linked-device keys are stored on the server.</li>
            </ul>
          </AlertDescription>
        </Alert>
        <div className="flex items-center gap-2">
          <Checkbox id="risk-ack" checked={ack} onCheckedChange={(v) => setAck(v === true)} />
          <Label htmlFor="risk-ack">I understand and accept these risks</Label>
        </div>
        {ack && (
          <Tabs defaultValue="qr">
            <TabsList>
              <TabsTrigger value="qr">QR code</TabsTrigger>
              <TabsTrigger value="phone">Phone code</TabsTrigger>
            </TabsList>
            <TabsContent value="qr" className="pt-4">
              <QrTab />
            </TabsContent>
            <TabsContent value="phone" className="pt-4">
              <PhoneTab />
            </TabsContent>
          </Tabs>
        )}
      </CardContent>
    </Card>
  )
}
