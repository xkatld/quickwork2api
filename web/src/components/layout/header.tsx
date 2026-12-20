import { cn } from '@/lib/utils'
import { Separator } from '@/components/ui/separator'
import { SidebarTrigger } from '@/components/ui/sidebar'

type HeaderProps = React.HTMLAttributes<HTMLElement> & {
  fixed?: boolean
  ref?: React.Ref<HTMLElement>
}

export function Header({ className, fixed, children, ...props }: HeaderProps) {
  return (
    <header className={cn('z-30 h-14', fixed && 'sticky top-0', className)} {...props}>
      <div className='mx-auto flex h-full w-full max-w-screen-2xl items-center gap-3 px-4 sm:px-6 lg:px-8'>
        <SidebarTrigger variant='ghost' className='-ms-1 size-8' />
        <Separator orientation='vertical' className='data-[orientation=vertical]:h-5' />
        {children}
      </div>
    </header>
  )
}
