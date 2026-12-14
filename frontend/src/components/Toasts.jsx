import { useEffect, useState } from 'react'
import { AnimatePresence, motion } from 'framer-motion'

export function Toasts() {
  const [toasts, setToasts] = useState([])
  useEffect(() => {
    const timers = new Set()
    let id = 0
    const onToast = (event) => {
      const toast = { ...event.detail, id: ++id }
      setToasts((items) => [...items.slice(-2), toast])
      const timer = setTimeout(() => {
        timers.delete(timer)
        setToasts((items) => items.filter((item) => item.id !== toast.id))
      }, 4500)
      timers.add(timer)
    }
    window.addEventListener('app:toast', onToast)
    return () => {
      window.removeEventListener('app:toast', onToast)
      timers.forEach(clearTimeout)
    }
  }, [])

  return (
      <div className="pointer-events-none fixed bottom-20 lg:bottom-5 left-1/2 z-50 flex w-full max-w-sm -translate-x-1/2 flex-col gap-2 px-4">
        <AnimatePresence>
          {toasts.map((t) => (
            <motion.div key={t.id}
              initial={{ opacity: 0, y: 20, scale: .96 }} animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, scale: .96 }}
              role={t.kind === 'bad' ? 'alert' : 'status'}
              className={`toast px-4 py-3 text-sm ${t.kind === 'bad' ? 'bad' : t.kind === 'warn' ? 'warn' : 'ok'}`}>
              {t.message}
            </motion.div>
          ))}
        </AnimatePresence>
      </div>
  )
}
