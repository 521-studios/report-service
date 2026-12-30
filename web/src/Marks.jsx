import { forwardRef } from 'react'
import { arrowPath, markUnit } from './marks.js'

const Mark = ({ mark, unit }) => {
  if (mark.type === 'box') return <rect x={mark.x} y={mark.y} width={mark.w} height={mark.h} rx={unit} />
  if (mark.type === 'arrow') return <path d={arrowPath(mark, unit)} />
  return <text x={mark.x} y={mark.y} fontSize={unit * 6}>{mark.text}</text>
}

// The marks over a picture of `size` ({ width, height } in image pixels). Each is
// drawn twice, dark under bright, so it shows on any background. Covers go
// under them all, as they will in the sent picture, so nothing looks hidden
// that an admin would see.
const Marks = forwardRef(({ marks, size, ...props }, ref) => {
  const unit = markUnit(size)
  return (
    <svg ref={ref} className='Report521__marks' viewBox={`0 0 ${size.width} ${size.height}`} {...props}>
      {marks.filter((mark) => mark.type === 'cover').map(({ x, y, w, h }, i) => (
        <rect key={i} className='Report521__cover' x={x} y={y} width={w} height={h} />
      ))}
      {marks.filter((mark) => mark.type !== 'cover').map((mark, i) => (
        <g key={i}>
          <g className='Report521__edge' strokeWidth={unit * 2}><Mark mark={mark} unit={unit} /></g>
          <g className='Report521__line' strokeWidth={unit}><Mark mark={mark} unit={unit} /></g>
        </g>
      ))}
    </svg>
  )
})

export default Marks
