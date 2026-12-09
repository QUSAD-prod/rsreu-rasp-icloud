export default {
  content: ['./index.html', './src/**/*.{js,jsx}'],
  theme: {
    extend: {
      fontFamily: { sans: ['Inter', 'system-ui', '-apple-system', 'Segoe UI', 'sans-serif'] },
      colors: {
        ink: '#070b18',
        accent: { DEFAULT: '#7c9cff', soft: '#a78bfa', mint: '#5eead4' },
      },
      borderRadius: { '4xl': '2rem' },
      boxShadow: {
        glass: '0 20px 60px -20px rgba(2,6,23,.75), inset 0 1px 0 rgba(255,255,255,.18)',
        glow: '0 0 0 1px rgba(124,156,255,.35), 0 12px 40px -12px rgba(124,156,255,.55)',
      },
    },
  },
  plugins: [],
}